package runtime

import (
	"fmt"
	"os"
	"os/exec"
	goruntime "runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Restrict changes to a disposable child process. Give it a real fd 3
// and a sparse descriptor above the new soft open-file limit.
func TestUnixMarkViaProc(t *testing.T) {
	if os.Getenv("GDAC_TEST_FD_CHILD") != "1" {
		src, err := os.Open("/dev/null")
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		cmd := exec.Command(os.Args[0], "-test.run=^TestUnixMarkViaProc$")
		cmd.Env = append(os.Environ(), "GDAC_TEST_FD_CHILD=1")
		cmd.ExtraFiles = []*os.File{src}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return
	}
	// Exercise procfs under the same prctl restrictions as the helper.
	goruntime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	get := func(fd int) int {
		f, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	high, err := unix.FcntlInt(3, unix.F_DUPFD, 96)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(high)
	var rl unix.Rlimit
	if err = unix.Getrlimit(unix.RLIMIT_NOFILE, &rl); err != nil {
		t.Fatal(err)
	}
	orig := rl
	rl.Cur = 64
	if err = unix.Setrlimit(unix.RLIMIT_NOFILE, &rl); err != nil {
		t.Fatal(err)
	}
	defer unix.Setrlimit(unix.RLIMIT_NOFILE, &orig)
	for _, fd := range []int{3, high} {
		if get(fd)&unix.FD_CLOEXEC != 0 {
			t.Fatal("unexpected starting flags")
		}
	}
	for _, cause := range []error{nil, unix.ENOSYS, unix.EINVAL, unix.EACCES, unix.EPERM} {
		for _, fd := range []int{3, high} {
			if _, err = unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
				t.Fatal(err)
			}
		}
		if cause == nil {
			err = markExecDescriptors()
		} else {
			err = finishCloseRange(cause, "/proc/self/fd")
		}
		if err != nil {
			t.Fatalf("cause %v: %v", cause, err)
		}
		for _, fd := range []int{0, 1, 2, 3, high} {
			if (get(fd)&unix.FD_CLOEXEC != 0) != (fd >= 3) {
				t.Fatalf("bad close-on-exec flag on %d", fd)
			}
		}
	}
	// Exec directly so a second exec.Cmd cannot sanitize the descriptors.
	script := fmt.Sprintf("test ! -e /proc/self/fd/3 && test ! -e /proc/self/fd/%d", high)
	t.Fatal(unix.Exec("/bin/sh", []string{"sh", "-c", script}, nil))
}

func TestUnixFDProtectionFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if err := finishCloseRange(nil, dir+"/absent"); err != nil {
		t.Fatal("successful close_range should not need procfs", err)
	}
	if err := finishCloseRange(unix.EIO, "/proc/self/fd"); err == nil || strings.Contains(err.Error(), "fallback") {
		t.Fatal("unexpected close_range failure was ignored", err)
	}
	for _, path := range []string{dir + "/absent", dir, "/proc/self"} {
		err := finishCloseRange(unix.EPERM, path)
		if err == nil {
			t.Fatalf("accepted invalid descriptor directory %q", path)
		}
		message := unixProbeError(err.Error()).Error()
		if !strings.Contains(message, "close_range") || !strings.Contains(message, "fcntl") || strings.Contains(message, dir) {
			t.Fatal(message)
		}
	}
	for _, name := range []string{"PR_SET_NO_NEW_PRIVS", "PR_SET_DUMPABLE", "close_range", "Unix credentials", "unrecognized"} {
		message := unixProbeError(name + ": secret").Error()
		if strings.Contains(message, "secret") || strings.HasPrefix(name, "PR_") && !strings.Contains(message, name) {
			t.Fatal(message)
		}
	}
}
