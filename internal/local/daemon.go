//go:build linux

package local

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// The daemon holds a process-associated record lock in addition to its
// directory flock. Ask the kernel for its owner instead of trusting a PID file.
func MarkDaemon(f *os.File) error {
	return unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK})
}

func DaemonPID(dir string) (int, error) {
	f, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	l := unix.Flock_t{Type: unix.F_RDLCK}
	if err = unix.FcntlFlock(f.Fd(), unix.F_GETLK, &l); err != nil {
		return 0, err
	}
	if l.Type == unix.F_UNLCK {
		return 0, nil
	}
	if l.Pid <= 1 {
		return 0, errors.New("cannot identify local daemon owner")
	}
	return int(l.Pid), nil
}

func StopDaemon(dir string) error {
	pid, err := DaemonPID(dir)
	if err != nil {
		return err
	}
	if pid == 0 {
		return errors.New("no daemon running in this node directory")
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	// A process may have exited between lock inspection and pidfd_open.
	if owner, err := DaemonPID(dir); err != nil || owner != pid {
		return errors.New("daemon owner changed, check again")
	}
	if err = unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0); err != nil {
		return err
	}
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 10000)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("shutdown requested, daemon still stopping")
	}
	return nil
}
