package runtime

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// This separate opt-in is only for a single full GPU. Never interpret
// ordinals, MIG names, vendor strings or virtual UUIDs as device paths.
var fullNVIDIA = regexp.MustCompile(`^GPU-[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

func (s Session) physicalCandidate() bool {
	if s.Runtime != "" && s.Runtime != "native" || len(s.GPUs) != 1 || !fullNVIDIA.MatchString(s.GPUs[0]) {
		return false
	}
	p := s.UnixGPU
	if p == nil {
		return gpuCandidate
	}
	pool := p.CPU.Pool
	return s.Unix != nil && p.Version == 1 && p.CPU.AllowUnix && p.UUID == s.GPUs[0] && p.CPU.Node == s.Node && pool.validate() == nil && pool.Read == s.Unix.Read && s.Unix.UID >= pool.First && s.Unix.UID <= pool.Last
}

type characterDevice struct {
	path         string
	major, minor uint32
}

// Resolve the approved UUID from the kernel driver, independently of
// CUDA_VISIBLE_DEVICES. Do not assume the CLI index equals the minor.
func nvidiaMapping(sys fs.FS, uuid string) ([]characterDevice, error) {
	if !fullNVIDIA.MatchString(uuid) {
		return nil, errors.New("expected a full NVIDIA GPU UUID")
	}
	files, err := fs.Glob(sys, "proc/driver/nvidia/gpus/*/information")
	if err != nil {
		return nil, err
	}
	seen := map[uint64]string{}
	ids := map[string]uint64{}
	for _, file := range files {
		buf, err := fs.ReadFile(sys, file)
		if err != nil {
			return nil, err
		}
		var id, minor string
		for line := range strings.SplitSeq(string(buf), "\n") {
			key, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(key) {
			case "GPU UUID":
				if id != "" {
					return nil, errors.New("ambiguous GPU UUID")
				}
				id = strings.TrimSpace(v)
			case "Device Minor":
				if minor != "" {
					return nil, errors.New("ambiguous GPU minor")
				}
				minor = strings.TrimSpace(v)
			}
		}
		n, err := strconv.ParseUint(minor, 10, 8)
		if !fullNVIDIA.MatchString(id) || err != nil || n >= 255 || seen[n] != "" {
			return nil, errors.New("invalid NVIDIA device mapping")
		}
		if _, ok := ids[id]; ok {
			return nil, errors.New("duplicate GPU UUID")
		}
		seen[n], ids[id] = id, n
	}
	n, ok := ids[uuid]
	if !ok {
		return nil, fmt.Errorf("no verified NVIDIA minor for %s", uuid)
	}
	devices, err := fs.ReadFile(sys, "proc/devices")
	if err != nil {
		return nil, err
	}
	var uvm uint64
	for line := range strings.SplitSeq(string(devices), "\n") {
		if line == "Block devices:" {
			break
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != "nvidia-uvm" {
			continue
		}
		if uvm != 0 {
			return nil, errors.New("ambiguous NVIDIA UVM driver")
		}
		uvm, err = strconv.ParseUint(fields[0], 10, 32)
		if err != nil || uvm == 0 || uvm == 195 {
			return nil, errors.New("invalid NVIDIA UVM major")
		}
	}
	if uvm == 0 {
		return nil, errors.New("NVIDIA UVM driver unavailable")
	}
	return []characterDevice{
		{fmt.Sprintf("/dev/nvidia%d", n), 195, uint32(n)},
		{"/dev/nvidiactl", 195, 255},
		{"/dev/nvidia-uvm", uint32(uvm), 0},
	}, nil
}

// Inspect and authorize exactly the same pinned character-device inode.
// No access to /dev as a tree, modeset, UVM tools or unassigned card nodes.
func (d characterDevice) allow(fd int) error {
	dev, err := unix.Openat2(unix.AT_FDCWD, d.path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return fmt.Errorf("map %s: %w", d.path, err)
	}
	defer unix.Close(dev)
	var st unix.Stat_t
	if err := unix.Fstat(dev, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(st.Rdev) != d.major || unix.Minor(st.Rdev) != d.minor {
		return fmt.Errorf("unexpected device identity for %s", d.path)
	}
	if err := unix.Faccessat(dev, "", unix.R_OK|unix.W_OK, unix.AT_EMPTY_PATH|unix.AT_EACCESS); err != nil {
		return fmt.Errorf("Job identity cannot access %s: %w", d.path, err)
	}
	return allowFD(fd, dev, llRead|llWrite|unix.LANDLOCK_ACCESS_FS_IOCTL_DEV, d.path)
}

func allowNVIDIA(fd int, uuid string) error {
	devices, err := nvidiaMapping(os.DirFS("/"), uuid)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if err := d.allow(fd); err != nil {
			return err
		}
	}
	for _, path := range []string{"/usr/local/nvidia/lib64", "/usr/local/nvidia/lib"} {
		if err := allowPath(fd, path, llRO, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Attach only this command's maps inode. Never allow /proc, a PID
	// directory, or another task's mappings. exec keeps this PID.
	if err := allowCommandMaps(fd); err != nil {
		return err
	}
	for _, path := range []string{"/proc/driver/nvidia/params", "/proc/driver/nvidia/version", "/proc/cpuinfo", "/proc/meminfo"} {
		if err := allowPath(fd, path, llRead, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func allowCommandMaps(fd int) error {
	return allowPath(fd, fmt.Sprintf("/proc/%d/maps", os.Getpid()), llRead, false)
}
