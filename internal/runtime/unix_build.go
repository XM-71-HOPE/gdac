package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"gdac/internal/domain"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

type venvBuild struct {
	UV, Python string
	Offline    bool
	Config     domain.EnvironmentConfig
}

// No dependency installation on the controller. The child has the same
// low-privilege identity as execution and a private scratch and cache.
func (b Backend) preparePrivate(ctx context.Context, dir string, i Instance) error {
	uv, err := exec.LookPath("uv")
	if err != nil {
		return err
	}
	python, err := interpreter(i)
	if err != nil {
		return err
	}
	group := i.Unix.UID
	if i.Base != "" {
		group = i.Unix.Read
	}
	if err := grantDirectory(dir, group, 0750); err != nil {
		return err
	}
	marker := filepath.Join(dir, "unix-building")
	if err := local.Write(marker, i.ID); err != nil {
		return err
	}
	env := filepath.Join(dir, "venv")
	tmp := filepath.Join(dir, ".build-tmp")
	for _, path := range []string{env, tmp} {
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
		if err := grantDirectory(path, i.Unix.UID, 0770); err != nil {
			return err
		}
	}
	s := Session{Unix: i.Unix, Job: i.Job, Runtime: "venv", Instance: dir, Work: tmp, Tmp: tmp, Outputs: tmp, Inputs: i.Inputs}
	cmd, err := restrictedCommand(s, "build")
	if err != nil {
		return err
	}
	req := struct {
		Command
		Build venvBuild
	}{Command{Session: s}, venvBuild{UV: uv, Python: python, Offline: os.Getenv("UV_OFFLINE") == "1", Config: i.Env.Config}}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	cmd.Stdin = bytes.NewReader(payload)
	// A failed or cancelled builder never creates a usable instance. Keep
	// an interrupted tree quarantined, including across controller restarts.
	var diag limitedDiagnostic
	cmd.Stderr = &diag
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("Unix uv setup: %w: %s", err, diag.String())
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	if i.Base != "" {
		if err := readGroupTree(env, i.Unix.Read, true); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	return os.Remove(marker)
}

// Bound retained diagnostics even if an installer prints indefinitely.
type limitedDiagnostic struct{ bytes.Buffer }

func (d *limitedDiagnostic) Write(b []byte) (int, error) {
	n := min(1024-d.Len(), len(b))
	if n > 0 {
		_, _ = d.Buffer.Write(b[:n])
	}
	return len(b), nil
}

// Do not let io.Copy bypass the limit via the embedded buffer.
func (d *limitedDiagnostic) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{d}, r)
}

func (v venvBuild) run(s Session) error {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return err
	}
	env := filepath.Join(s.Instance, "venv")
	run := func(args ...string) error {
		cmd := exec.Command(v.UV, args...)
		cmd.Env = []string{"LANG=C.UTF-8", "PATH=/usr/bin:/bin", "HOME=" + s.Tmp, "TMPDIR=" + s.Tmp,
			"UV_CACHE_DIR=" + s.Tmp + "/cache", "UV_LINK_MODE=copy", "UV_PYTHON_DOWNLOADS=never", "UV_PROJECT_ENVIRONMENT=" + env}
		if v.Offline {
			cmd.Env = append(cmd.Env, "UV_OFFLINE=1")
		}
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		e := cmd.Run()
		for {
			_, err := unix.Wait4(-1, nil, 0, nil)
			if errors.Is(err, unix.ECHILD) {
				return e
			}
			if err != nil && !errors.Is(err, unix.EINTR) {
				return err
			}
		}
	}
	if err := run("venv", "--python", v.Python, env); err != nil {
		return err
	}
	if v.Config.Project != "" {
		path, ok := s.Inputs[v.Config.Project]
		if !ok {
			return errors.New("missing project mapping")
		}
		return run("sync", "--locked", "--python", v.Python, "--project", path)
	}
	if len(v.Config.Dependencies) > 0 {
		return run(append([]string{"pip", "install", "--python", env + "/bin/python", "--"}, v.Config.Dependencies...)...)
	}
	return nil
}

// Traverse only a sealed GDAC-owned tree. Never follow symlinks or alter
// multiply-linked files. An installed interpreter can itself be a symlink.
func readGroupTree(path string, gid uint32, venv bool) error {
	root, err := scratchDirectory(nil, path)
	if err != nil {
		return err
	}
	defer root.Close()
	owner := uint32(os.Geteuid())
	var visit func(*os.File) error
	visit = func(f *os.File) error {
		var st unix.Stat_t
		if err := unix.Fstat(int(f.Fd()), &st); err != nil {
			return err
		}
		mode := os.FileMode(0640)
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			mode = 0750
			entries, err := f.ReadDir(-1)
			if err != nil {
				return err
			}
			for _, de := range entries {
				if venv && de.Type()&os.ModeSymlink != 0 {
					continue
				}
				if !de.IsDir() && !de.Type().IsRegular() {
					return errors.New("unexpected non-regular entry in shared tree")
				}
				child, err := scratchOpen(int(f.Fd()), de.Name(), unix.O_RDONLY)
				if err != nil {
					return err
				}
				err = visit(child)
				child.Close()
				if err != nil {
					return err
				}
			}
		case unix.S_IFREG:
			if st.Nlink != 1 {
				return errors.New("shared input has an unexpected hard link")
			}
			if st.Mode&0111 != 0 {
				mode = 0750
			}
		default:
			return errors.New("unsupported shared input type")
		}
		if !venv && (st.Uid != owner || gid != 0 && owner != 0) {
			return errors.New("managed package owner mismatch")
		}
		if !venv && gid == 0 {
			// Private staging can be resumed after a failed group handoff.
			// Only remove access. Never add owner bits or change ownership.
			if st.Mode&07077 == 0 {
				return nil
			}
			return f.Chmod(os.FileMode(st.Mode & 0700))
		}
		if st.Uid == 0 && st.Gid == gid && st.Mode&07777 == uint32(mode) {
			return nil
		}
		if err := f.Chown(0, int(gid)); err != nil {
			return err
		}
		return f.Chmod(mode)
	}
	return visit(root)
}
