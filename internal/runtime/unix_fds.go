package runtime

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// Called in the single-purpose, unprivileged helper before it reads a launch
// request. No other goroutine receives or opens inheritable descriptors here.
func markExecDescriptors() error {
	return finishCloseRange(unix.CloseRange(3, 0xffffffff, unix.CLOSE_RANGE_CLOEXEC), "/proc/self/fd")
}

func finishCloseRange(err error, path string) error {
	if err == nil {
		return nil
	}
	switch err {
	case unix.EPERM, unix.EACCES, unix.ENOSYS, unix.EINVAL:
		// Some containers filter close_range even when fcntl is allowed.
		if fallback := markViaProc(path); fallback != nil {
			return fmt.Errorf("close_range: %v, descriptor fallback: %w", err, fallback)
		}
		return nil
	default:
		return fmt.Errorf("close_range: %w", err)
	}
}

// RLIMIT_NOFILE can be lowered after a descriptor is opened. Walk the
// kernel's actual list, including the directory itself as a completeness
// check. Never proceed on a failed enumeration or an unverifiable flag.
func markViaProc(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &fs); err != nil {
		return fmt.Errorf("fstatfs: %w", err)
	}
	if fs.Type != unix.PROC_SUPER_MAGIC {
		return errors.New("expected procfs descriptor directory")
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	sawDir := false
	for _, name := range names {
		n, err := strconv.ParseUint(name, 10, 31)
		if err != nil {
			return errors.New("invalid descriptor in procfs")
		}
		fd := uintptr(n)
		if fd == dir.Fd() {
			sawDir = true
		}
		if fd < 3 {
			continue
		}
		flags, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
		if err != nil {
			return fmt.Errorf("fcntl(F_GETFD): %w", err)
		}
		if flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		if _, err := unix.FcntlInt(fd, unix.F_SETFD, flags|unix.FD_CLOEXEC); err != nil {
			return fmt.Errorf("fcntl(F_SETFD): %w", err)
		}
		flags, err = unix.FcntlInt(fd, unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			return errors.New("fcntl failed to verify FD_CLOEXEC")
		}
	}
	if !sawDir {
		return errors.New("incomplete descriptor list")
	}
	return nil
}
