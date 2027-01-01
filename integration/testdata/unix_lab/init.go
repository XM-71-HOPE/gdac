// PID 1 in the disposable QEMU guest. Do not run on a host.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

// Set only at build time by replay.sh.
var profile string

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	if os.Getpid() != 1 {
		panic("guest init only")
	}
	must(unix.Mount("devtmpfs", "/dev", "devtmpfs", 0, ""))
	f, err := os.OpenFile("/dev/console", os.O_RDWR, 0)
	must(err)
	os.Stdout, os.Stderr = f, f
	defer unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF)
	must(unix.Mount("proc", "/proc", "proc", 0, ""))
	must(unix.Mount("sysfs", "/sys", "sysfs", 0, ""))
	must(unix.Mount("tmpfs", "/tmp", "tmpfs", 0, "mode=1777"))
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	must(err)
	ifr, err := unix.NewIfreq("lo")
	must(err)
	ifr.SetUint16(unix.IFF_UP)
	must(unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr))
	must(unix.Close(fd))
	must(os.MkdirAll("/dev/shm", 0755))
	must(unix.Mount("tmpfs", "/dev/shm", "tmpfs", 0, "mode=1777,size=16m"))
	must(os.WriteFile("/dev/shm/canary", []byte("synthetic"), 0644))
	pattern := "^TestUnix(PythonWorker|IPC)Lab$"
	expected := "private-shm"
	switch profile {
	case "limited":
		expected = "private-sockets"
	case "private":
	case "lifecycle":
		pattern = "^TestUnixWorkerLab$"
	default:
		panic("missing lab profile")
	}
	c := exec.Command("/bin/lltest", "-test.v", "-test.run", pattern, "-test.timeout", "220s")
	c.Stdout, c.Stderr, c.Dir = f, f, "/tmp"
	c.Env = []string{"PATH=/usr/bin:/bin", "GDAC_UNIX_LAB=1", "GDAC_UNIX_PYTHON_LAB=1", "GDAC_UNIX_EXTENDED=1", "TMPDIR=/tmp", "HOME=/tmp", "GOMAXPROCS=2", "GDAC_UNIX_LAB_IPC=" + expected}
	fmt.Println("CPU guest profile", profile)
	if profile == "limited" {
		// The bounding set is per thread. Fork on this same thread. The
		// test child independently checks both CapBnd and CapEff after exec.
		runtime.LockOSThread()
		must(unix.Prctl(unix.PR_CAPBSET_DROP, unix.CAP_SYS_ADMIN, 0, 0, 0))
	}
	fmt.Println("VM result:", c.Run())
}
