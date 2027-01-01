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
	"unsafe"

	"gdac/internal/identity"
	"golang.org/x/sys/unix"
)

// ABI 8 is required to confine every OS thread before spawning any command.
func landlockABI() (int, error) {
	n, _, e := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if e != 0 {
		return 0, fmt.Errorf("Landlock query: %w", e)
	}
	if n < 8 {
		return int(n), fmt.Errorf("Landlock ABI 8 or later required, got %d", n)
	}
	return int(n), nil
}

type llPolicy struct{ FS, Net, Scope uint64 }

const (
	llRead  = unix.LANDLOCK_ACCESS_FS_READ_FILE
	llWrite = unix.LANDLOCK_ACCESS_FS_WRITE_FILE
	llList  = unix.LANDLOCK_ACCESS_FS_READ_DIR
	llRO    = llRead | llList | unix.LANDLOCK_ACCESS_FS_EXECUTE
	llRW    = llRO | llWrite | unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REFER | unix.LANDLOCK_ACCESS_FS_MAKE_SYM
	llScope = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
)

func filePolicy(abi int) llPolicy {
	p := llPolicy{FS: (unix.LANDLOCK_ACCESS_FS_IOCTL_DEV << 1) - 1, Net: unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP}
	if abi >= 9 {
		p.FS |= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}
	if abi >= 10 {
		p.Net |= unix.LANDLOCK_ACCESS_NET_BIND_UDP | unix.LANDLOCK_ACCESS_NET_CONNECT_SEND_UDP
	}
	return p
}

func confine(p llPolicy, rules func(int) error) error {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	fd, _, e := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&p)), unsafe.Sizeof(p), 0)
	if e != 0 {
		return fmt.Errorf("create Landlock domain: %w", e)
	}
	defer unix.Close(int(fd))
	if rules != nil {
		if err := rules(int(fd)); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	_, _, e = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, unix.LANDLOCK_RESTRICT_SELF_TSYNC, 0)
	if e != 0 {
		return fmt.Errorf("synchronize Landlock domain: %w", e)
	}
	return nil
}

// Path rules refer to inodes. Resolve only system library aliases. Inputs
// and managed directories must not redirect any path component.
func allowPath(fd int, path string, rights uint64, system bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return errors.New("unsafe policy path")
	}
	how := unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS}
	if system {
		how.Resolve = unix.RESOLVE_NO_MAGICLINKS
	}
	if rights&llList != 0 {
		how.Flags |= unix.O_DIRECTORY
	}
	f, err := unix.Openat2(unix.AT_FDCWD, path, &how)
	if err != nil {
		return fmt.Errorf("map %s: %w", path, err)
	}
	defer unix.Close(f)
	if rights&llList != 0 {
		if err := unix.Faccessat(f, "", unix.R_OK|unix.X_OK, unix.AT_EMPTY_PATH|unix.AT_EACCESS); err != nil {
			return fmt.Errorf("cannot traverse %s: %w", path, err)
		}
	}
	return allowFD(fd, f, rights, path)
}

func allowFD(fd, f int, rights uint64, path string) error {
	a := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(f)}
	_, _, e := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(fd), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&a)), 0, 0, 0)
	if e != 0 {
		return fmt.Errorf("allow %s: %w", path, e)
	}
	return nil
}

func (s Session) applyPolicy(check bool, uv string) error {
	abi, err := landlockABI()
	if err != nil {
		return err
	}
	policy := filePolicy(abi)
	if s.IPC != "" {
		policy.Net = 0
	}
	return confine(policy, func(fd int) error {
		for _, path := range []string{"/bin", "/usr/bin", "/lib", "/lib64", "/usr/lib", "/usr/lib64"} {
			if err := allowPath(fd, path, llRO, true); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		for _, path := range []string{"/etc/ld.so.cache", "/etc/localtime", "/dev/urandom", "/dev/random"} {
			if err := allowPath(fd, path, llRead, true); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := allowPath(fd, "/dev/null", llRead|llWrite, true); err != nil {
			return err
		}
		for alias, path := range s.Inputs {
			if !identity.ValidName(alias) {
				return errors.New("invalid input alias")
			}
			if err := allowPath(fd, path, llRO, false); err != nil {
				return fmt.Errorf("input %s: %w", alias, err)
			}
		}
		if len(s.GPUs) > 0 {
			if !s.physicalCandidate() {
				return errors.New("invalid physical GPU binding")
			}
			if s.UnixGPU != nil {
				if err := verifyGPUDevice(s.UnixGPU.UUID); err != nil {
					return err
				}
			}
			if err := allowNVIDIA(fd, s.GPUs[0]); err != nil {
				return err
			}
		}
		if check {
			return nil
		}
		if s.IPC != "" {
			if err := s.permitIPC(fd, abi); err != nil {
				return err
			}
			for _, path := range []string{"/etc/hosts", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/passwd", "/etc/group", "/proc/cpuinfo", "/proc/meminfo", "/proc/stat", "/proc/uptime"} {
				if err := allowPath(fd, path, llRead, true); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			for _, path := range []string{"/etc/ssl/certs", "/etc/pki/tls/certs"} {
				if err := allowPath(fd, path, llList|llRead, true); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
		if s.Runtime == "venv" {
			perms := uint64(llRW)
			if s.ReadOnly {
				perms = llRO
			}
			if err := allowPath(fd, filepath.Join(s.Instance, "venv"), perms, false); err != nil {
				return err
			}
			if uv != "" {
				if err := allowPath(fd, uv, llRead|unix.LANDLOCK_ACCESS_FS_EXECUTE, true); err != nil {
					return err
				}
			}
		}
		if err := allowPath(fd, s.Work, llList, false); err != nil {
			return err
		}
		for _, dir := range []string{s.Outputs, s.Tmp} {
			if err := allowPath(fd, dir, llRW, false); err != nil {
				return err
			}
		}
		return nil
	})
}

func restrictedCommand(s Session, mode string) (*exec.Cmd, error) {
	return restrictedCommandContext(context.Background(), s, mode)
}
func restrictedCommandContext(ctx context.Context, s Session, mode string) (*exec.Cmd, error) {
	if os.Geteuid() != 0 || s.Unix == nil || s.Unix.UID == 0 || len(s.GPUs) != 0 && (mode != "execute" && mode != "probe-gpu" || !s.physicalCandidate()) {
		return nil, errors.New("invalid Unix isolation request")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "__gdac-isolate", mode)
	cmd.Dir = s.Work
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: s.Unix.UID, Gid: s.Unix.UID, Groups: []uint32{s.Unix.Read}}}
	if mode == "check" || mode == "probe" || mode == "probe-gpu" {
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
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return err
	}
	if err := unix.CloseRange(3, 0xffffffff, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return err
	}
	var data struct {
		Command
		Build *venvBuild
	}
	if mode == "execute" || mode == "gpu-shell" {
		if err := readLaunch(os.Stdin, &data.Command); err != nil {
			return err
		}
	} else if err := json.NewDecoder(os.Stdin).Decode(&data); err != nil {
		return err
	}
	c := data.Command
	s := c.Session
	if err := checkCredentials(s.Unix); err != nil {
		return err
	}
	if mode == "probe" || mode == "probe-gpu" {
		if mode == "probe-gpu" && (s.UnixGPU == nil || !s.physicalCandidate()) {
			return errors.New("invalid dedicated GPU probe")
		}
		if err := unix.Access(s.Work, unix.X_OK); err != nil {
			return fmt.Errorf("cannot traverse node directory: %w", err)
		}
		if err := confine(llPolicy{Scope: llScope}, nil); err != nil {
			return err
		}
		if err := s.applyPolicy(true, ""); err != nil {
			return err
		}
		return unix.Exec("/bin/true", []string{"true"}, []string{"PATH=/usr/bin:/bin"})
	}
	if mode == "execute" && len(s.GPUs) > 0 {
		return gpuReaper(c)
	}
	if mode == "gpu-shell" && !s.physicalCandidate() {
		return errors.New("invalid GPU shell")
	}
	if mode != "check" && mode != "build" && mode != "execute" && mode != "gpu-shell" {
		return errors.New("invalid isolation helper mode")
	}
	var uv string
	if mode == "build" {
		if data.Build == nil {
			return errors.New("missing venv setup request")
		}
		uv = data.Build.UV
	}
	if mode == "check" || mode == "build" {
		if err := confine(llPolicy{Scope: llScope}, nil); err != nil {
			return err
		}
	}
	if err := s.applyPolicy(mode == "check", uv); err != nil {
		return err
	}
	if mode == "check" {
		for alias, path := range s.Inputs {
			err := filepath.WalkDir(path, func(name string, d fs.DirEntry, err error) error {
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
		return data.Build.run(s)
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
		if k == "TMPDIR" && s.IPC != "" {
			val = s.tmpAlias()
		}
		if err := os.Setenv(k, val); err != nil {
			return err
		}
	}
	if mode == "gpu-shell" {
		if s.UnixGPU != nil {
			// Limit the dynamic loader to the same NVIDIA directories as the file policy.
			if err := os.Setenv("LD_LIBRARY_PATH", "/usr/local/nvidia/lib64:/usr/local/nvidia/lib"); err != nil {
				return err
			}
		}
		return gpuShell(c.Script)
	}
	return inner(c.Script)
}
