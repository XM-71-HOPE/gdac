package runtime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gdac/internal/identity"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// One root-owned launcher creates the signal and abstract socket scope for
// an Attempt. It never executes a shell. Each command has a separate trusted
// watcher and a fresh unprivileged helper below the common scope.
func (b Backend) dispatchScoped(c Command, exe string, log *os.File) error {
	control := filepath.Join(c.Session.Work, ".control")
	if _, err := os.Lstat(filepath.Join(control, "closed")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("Unix session closed or inaccessible")
	}
	if err := local.Write(filepath.Join(control, "run-"+c.ID), true); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(control, "owner")); err == nil {
		return nil
	}
	child := exec.Command(exe, "__gdac-scope", c.Session.Work)
	child.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	child.Stdout, child.Stderr = log, log
	if err := child.Start(); err != nil {
		return err
	}
	go func() { _ = child.Wait() }()
	return nil
}

func scopeBroker(work string) error {
	if os.Geteuid() != 0 {
		return errors.New("missing Unix session controller identity")
	}
	if err := unix.CloseRange(3, 0xffffffff, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return err
	}
	control := filepath.Join(work, ".control")
	// Never recreate a lost domain or replay pending requests after a crash.
	f, err := os.OpenFile(filepath.Join(control, "owner"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	if err := confine(llPolicy{Scope: llScope}, nil); err != nil {
		return err
	}
	var session Session
	if err := local.Read(filepath.Join(work, "session"), &session); err != nil {
		return err
	}
	if session.Work != work || session.Unix == nil {
		return errors.New("missing isolated session")
	}
	setupErr := session.startIPC()
	if setupErr == nil {
		defer session.removeAlias()
	}
	root := filepath.Dir(filepath.Dir(work))
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for {
		files, err := os.ReadDir(control)
		if err != nil {
			return err
		}
		for _, de := range files {
			name := de.Name()
			if name == "closed" {
				return nil
			}
			id, ok := strings.CutPrefix(name, "run-")
			if !ok || !identity.ValidName(id) {
				continue
			}
			dir := filepath.Join(root, "commands", id)
			var c Command
			if err := local.Read(filepath.Join(dir, "request"), &c); err != nil {
				return err
			}
			if c.ID != id || !reflect.DeepEqual(c.Session, session) {
				return errors.New("command does not belong to this scope")
			}
			if err := os.Remove(filepath.Join(control, name)); err != nil {
				return err
			}
			if setupErr != nil {
				if err := local.Write(filepath.Join(dir, "status"), Status{ID: id, Attempt: c.Session.Attempt, Done: true, Detail: setupErr.Error()}); err != nil {
					return err
				}
				continue
			}
			log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				return err
			}
			child := exec.Command(exe, "__watch", dir)
			child.Stdout, child.Stderr = log, log
			err = child.Start()
			log.Close()
			if err != nil {
				if err := local.Write(filepath.Join(dir, "status"), Status{ID: id, Attempt: c.Session.Attempt, Done: true, Detail: err.Error()}); err != nil {
					return err
				}
				continue
			}
			go func() { _ = child.Wait() }()
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Only a dedicated watcher may call this after its helper was reaped.
// ECHILD is necessary for release. After an explicit kill we operate only
// on our own children, confirmed via stable pidfds, never a job-supplied PID.
func reconcileChildren(kill bool) error {
	for {
		pid, err := unix.Wait4(-1, nil, unix.WNOHANG, nil)
		if errors.Is(err, unix.ECHILD) {
			return nil
		}
		if errors.Is(err, unix.EINTR) || pid > 0 {
			continue
		}
		if err != nil {
			return err
		}
		if !kill {
			return errors.New("isolated helper lost with live descendants")
		}
		if err := stopAdopted(); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func stopAdopted() error {
	paths, err := filepath.Glob("/proc/self/task/*/children")
	if err != nil || len(paths) == 0 {
		return errors.New("cannot enumerate adopted processes")
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, v := range strings.Fields(string(data)) {
			pid, err := strconv.Atoi(v)
			if err != nil || pid <= 0 {
				return fmt.Errorf("invalid child PID %q", v)
			}
			fd, err := unix.PidfdOpen(pid, 0)
			if errors.Is(err, unix.ESRCH) {
				continue
			}
			if err != nil {
				return err
			}
			var info unix.Siginfo
			err = unix.Waitid(unix.P_PIDFD, fd, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
			if err == nil {
				err = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
			}
			unix.Close(fd)
			if err != nil && !errors.Is(err, unix.ESRCH) && !errors.Is(err, unix.ECHILD) {
				return err
			}
		}
	}
	return nil
}
