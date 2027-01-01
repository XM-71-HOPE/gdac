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
	// Verify the guest's actual capabilities, independently of its kernel command line.
	_, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != unix.EOPNOTSUPP && errno != unix.ENOSYS {
		panic("expected no Landlock support")
	}
	fmt.Println("Landlock unavailable", errno)
	pattern := "^TestUnix(PythonWorker|IPC)Lab$"
	switch profile {
	case "gpu":
		mockDriver()
		pattern = "^TestUnixSyntheticGPUWorkerLab$"
	case "limited":
	case "lifecycle":
		pattern = "^TestUnixWorkerLab$"
	default:
		panic("missing lab profile")
	}
	c := exec.Command("/bin/unixlab", "-test.v", "-test.run", pattern, "-test.timeout", "220s")
	c.Stdout, c.Stderr, c.Dir = f, f, "/tmp"
	c.Env = []string{"PATH=/usr/bin:/bin", "GDAC_UNIX_LAB=1", "GDAC_UNIX_PYTHON_LAB=1", "GDAC_UNIX_EXTENDED=1", "TMPDIR=/tmp", "HOME=/tmp", "GOMAXPROCS=2", "GDAC_UNIX_QEMU=1"}
	fmt.Println("Offline guest profile", profile)
	// The bounding set is per thread. Fork on this same thread. The
	// test child independently checks both CapBnd and CapEff after exec.
	runtime.LockOSThread()
	must(unix.Prctl(unix.PR_CAPBSET_DROP, unix.CAP_SYS_ADMIN, 0, 0, 0))
	fmt.Println("VM result:", c.Run())
}

// Synthetic metadata in the disposable guest only. No driver or physical
// device is present. Exercise the real binaries, O_PATH checks and
// lifecycle independently of the separate CUDA test. No device is opened.
func mockDriver() {
	const uuid = "GPU-01234567-0000-0000-0000-000000000042"
	const second = "GPU-01234567-0000-0000-0000-000000000043"
	for path, dev := range map[string]uint64{
		"/dev/nvidia5":    unix.Mkdev(195, 5),
		"/dev/nvidia2":    unix.Mkdev(195, 2),
		"/dev/nvidiactl":  unix.Mkdev(195, 255),
		"/dev/nvidia-uvm": unix.Mkdev(510, 0),
	} {
		must(unix.Mknod(path, unix.S_IFCHR|0666, int(dev)))
		must(os.Chmod(path, 0666))
	}
	must(os.MkdirAll("/mock/nvidia/gpus/0000:02:00.0", 0755))
	must(os.WriteFile("/mock/gdac-test", []byte(uuid), 0444))
	must(os.WriteFile("/mock/nvidia/gpus/0000:02:00.0/information", []byte("GPU UUID: "+uuid+"\nDevice Minor: 2\n"), 0444))
	must(os.MkdirAll("/mock/nvidia/gpus/0000:05:00.0", 0755))
	must(os.WriteFile("/mock/nvidia/gpus/0000:05:00.0/information", []byte("GPU UUID: "+second+"\nDevice Minor: 5\n"), 0444))
	must(unix.Mount("/mock", "/proc/driver", "", unix.MS_BIND, ""))
	must(os.WriteFile("/mock-devices", []byte("Character devices:\n195 nvidia\n510 nvidia-uvm\nBlock devices:\n"), 0444))
	must(unix.Mount("/mock-devices", "/proc/devices", "", unix.MS_BIND, ""))
	must(os.WriteFile("/usr/bin/nvidia-smi", []byte(`#!/bin/sh
case "$1" in
 --query-gpu=uuid,name,memory.total,memory.free,utilization.gpu)
  echo "`+uuid+`, NVIDIA Test, 4096, 4012, 0"
  echo "`+second+`, NVIDIA Second, 8192, 8108, 0";;
 --query-compute-apps=gpu_uuid,pid,used_memory) ;;
 *) exit 17;;
esac
`), 0755))
}
