package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"syscall"

	"gdac/internal/identity"
	"golang.org/x/sys/unix"
)

func restrictedCommand(s Session, mode string) (*exec.Cmd, error) {
	return restrictedCommandContext(context.Background(), s, mode)
}
func restrictedCommandContext(ctx context.Context, s Session, mode string) (*exec.Cmd, error) {
	if os.Geteuid() != 0 || s.Unix == nil || (uidPool{s.Unix.UID, s.Unix.UID, s.Unix.Read}).validate() != nil || len(s.GPUs) != 0 && mode != "execute" {
		return nil, errors.New("invalid Unix execution request")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "__gdac-isolate", mode)
	cmd.Dir = s.Work
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: s.Unix.UID, Gid: s.Unix.UID, Groups: []uint32{s.Unix.Read}}}
	if mode == "check" || mode == "probe" {
		payload, err := json.Marshal(Command{Session: s})
		if err != nil {
			return nil, err
		}
		cmd.Stdin = bytes.NewReader(payload)
	}
	return cmd, nil
}

func checkCredentials(who *jobIdentity) error {
	if who == nil || who.UID < 10000 || who.Read < 10000 || who.Read == who.UID {
		return errors.New("missing isolated user")
	}
	u := int(who.UID)
	r, e, s := unix.Getresuid()
	gr, ge, gs := unix.Getresgid()
	groups, err := os.Getgroups()
	if err != nil || r != u || e != u || s != u || gr != u || ge != u || gs != u || !slices.Equal(groups, []int{int(who.Read)}) {
		return errors.New("unexpected Unix identity or groups")
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if err := unix.Capget(&header, &caps[0]); err != nil {
		return err
	}
	if caps != [2]unix.CapUserData{} {
		return errors.New("job helper inherited capabilities")
	}
	return nil
}

func isolatedHelper(mode string) error {
	if os.Geteuid() == 0 {
		return errors.New("refusing privileged job helper")
	}
	// PR_SET_NO_NEW_PRIVS is thread-local. Pin all forks to this thread
	// through the end of this single-purpose helper.
	goruntime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("PR_SET_NO_NEW_PRIVS: %w", err)
	}
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("PR_SET_DUMPABLE: %w", err)
	}
	if err := markExecDescriptors(); err != nil {
		return err
	}
	unix.Umask(0077)
	var data struct {
		Command
		Build *venvBuild
	}
	if mode == "execute" {
		if err := readLaunch(os.Stdin, &data.Command); err != nil {
			return err
		}
	} else if err := json.NewDecoder(os.Stdin).Decode(&data); err != nil {
		return err
	}
	c := data.Command
	s := c.Session
	if err := checkCredentials(s.Unix); err != nil {
		return fmt.Errorf("Unix credentials: %w", err)
	}
	if mode == "probe" {
		if err := unix.Access(s.Work, unix.X_OK); err != nil {
			return err
		}
		if s.Instance != "" {
			if err := unix.Access(s.Instance, unix.X_OK); err != nil {
				return err
			}
		}
		return unix.Exec("/bin/true", []string{"true"}, []string{"PATH=/usr/bin:/bin"})
	}
	if mode != "check" && mode != "build" && mode != "execute" {
		return errors.New("invalid Unix helper mode")
	}
	if mode == "check" {
		for alias, path := range s.Inputs {
			if !identity.ValidName(alias) || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
				return errors.New("invalid input mapping")
			}
			dir, err := scratchDirectory(nil, path)
			if err != nil {
				return fmt.Errorf("input %s: %w", alias, err)
			}
			dir.Close()
			err = filepath.WalkDir(path, func(name string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					return nil
				}
				if !d.Type().IsRegular() {
					return errors.New("unsupported input type")
				}
				f, err := os.Open(name)
				if err != nil {
					return err
				}
				return f.Close()
			})
			if err != nil {
				return fmt.Errorf("input %s is not readable by Job UID: %w", alias, err)
			}
		}
		return nil
	}
	if mode == "build" {
		if data.Build == nil {
			return errors.New("missing venv setup request")
		}
		return data.Build.run(s)
	}
	if err := checkNVIDIA(s.GPUs); err != nil {
		return err
	}
	if len(s.GPUs) > 0 {
		if err := os.Setenv("LD_LIBRARY_PATH", "/usr/local/nvidia/lib64:/usr/local/nvidia/lib"); err != nil {
			return err
		}
	}
	// The launch authorization follows this setup. Only the explicit
	// environment is inherited, never daemon variables or control FDs.
	if err := checkCredentials(s.Unix); err != nil {
		return err
	}
	for _, v := range s.variables(c.Reason) {
		k, val, _ := strings.Cut(v, "=")
		if k == "PATH" {
			val = strings.Replace(val, ":/gdac-tools:", ":", 1)
		}
		if val == "/job" || strings.HasPrefix(val, "/job/") {
			val = s.Work + val[len("/job"):]
		}
		if k == "TMPDIR" {
			val = s.tmpAlias()
		}
		if err := os.Setenv(k, val); err != nil {
			return err
		}
	}
	return inner(c.Script)
}
