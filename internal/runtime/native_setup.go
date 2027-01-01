package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// Native and venv share a local policy. No Job, remote API or lab file
// can grant this permission. The daemon reads it before new preparations.
const nativePolicyFile = "runtime-native.json"

type NativeOptions struct {
	AllowUnix         bool
	GPU               string
	UIDRange, ReadGID string
}

type NativeReport struct {
	GPU         string   `json:"unix_gpu,omitempty"`
	IdleMiB     *int     `json:"unix_gpu_idle_mib,omitempty"`
	IPC         string   `json:"unix_ipc,omitempty"`
	Runtime     string   `json:"runtime"`
	Node        string   `json:"node"`
	Backend     string   `json:"backend"`
	UnixAllowed bool     `json:"unix_allowed"`
	Changed     bool     `json:"changed"`
	UIDRange    string   `json:"uid_range,omitempty"`
	ReadGID     uint32   `json:"read_gid,omitempty"`
	LandlockABI int      `json:"landlock_abi,omitempty"`
	Diagnostics []string `json:"diagnostics"`
}

type nativePolicy struct {
	IPC       string  `json:"ipc"`
	Version   int     `json:"version"`
	Node      string  `json:"node"`
	AllowUnix bool    `json:"allow_unix"`
	Pool      uidPool `json:"pool"`
}

func (o NativeOptions) requestedPool() (uidPool, error) {
	if !o.AllowUnix {
		if o.UIDRange != "" || o.ReadGID != "" {
			return uidPool{}, errors.New("--uid-range and --read-gid require --allow-unix")
		}
		return uidPool{}, nil
	}
	lo, hi, ok := strings.Cut(o.UIDRange, "-")
	first, e1 := strconv.ParseUint(lo, 10, 32)
	last, e2 := strconv.ParseUint(hi, 10, 32)
	read, e3 := strconv.ParseUint(o.ReadGID, 10, 32)
	if !ok || e1 != nil || e2 != nil || e3 != nil {
		return uidPool{}, errors.New("use --allow-unix --uid-range FIRST-LAST --read-gid GID with reserved numeric IDs")
	}
	p := uidPool{First: uint32(first), Last: uint32(last), Read: uint32(read)}
	return p, p.validate()
}

// Only a missing executable or a capability denial during this fixed
// preflight permits another backend. Never retry a build or command.
func bubblewrapAvailable(ctx context.Context) (bool, error) {
	path, err := exec.LookPath("bwrap")
	if errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append(baseArgs(), "/bin/true")...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		reason := strings.ToLower(string(out))
		if strings.Contains(reason, "namespace") && (strings.Contains(reason, "operation not permitted") ||
			strings.Contains(reason, "permission denied") || strings.Contains(reason, "no permissions to create") ||
			strings.Contains(reason, "not enabled") || strings.Contains(reason, "does not allow")) {
			return false, nil
		}
	}
	return false, fmt.Errorf("Bubblewrap preflight failed: %w: %.512s", err, out)
}

func (b Backend) policyPath() string { return filepath.Join(filepath.Dir(b.Root), nativePolicyFile) }

// Require an administrator-owned path, including ancestors. A sticky
// root-owned /tmp may hold a private test deployment. Never chmod it.
func trustedNodePath(dir string) error {
	if os.Geteuid() != 0 {
		return errors.New("Unix setup requires a local root administrator and root-owned gdacd")
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
		return errors.New("invalid local node directory")
	}
	for d := dir; d != "/"; d = filepath.Dir(d) {
		var st unix.Stat_t
		if err := unix.Lstat(d, &st); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || st.Mode&0022 != 0 && (d == dir || st.Mode&unix.S_ISVTX == 0) {
			return fmt.Errorf("unsafe node path %s: require root-owned directories without symlinks or untrusted writers", d)
		}
	}
	return nil
}

func readLocalPolicy[T any](path string) (T, bool, error) {
	var p T
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return p, false, nil
	} else if err != nil {
		return p, false, err
	}
	if err := trustedNodePath(filepath.Dir(path)); err != nil {
		return p, false, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return p, false, err
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return p, false, err
	}
	if st.Uid != 0 || st.Mode != unix.S_IFREG|0600 || st.Nlink != 1 || st.Size > 4096 {
		return p, false, fmt.Errorf("%s must be a private root-owned regular file (0600)", filepath.Base(path))
	}
	dec := json.NewDecoder(io.LimitReader(f, 4097))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF {
		return p, false, fmt.Errorf("invalid %s", filepath.Base(path))
	}
	return p, true, nil
}
func (b Backend) nativePolicy() (nativePolicy, bool, error) {
	p, ok, err := readLocalPolicy[nativePolicy](b.policyPath())
	if !ok || err != nil {
		return p, ok, err
	}
	if p.Version != 1 || p.Node != b.Node || !p.AllowUnix || p.IPC != ipcShm && p.IPC != ipcSockets || p.Pool.validate() != nil {
		return p, false, errors.New("invalid or mismatched runtime-native.json")
	}
	return p, true, nil
}

func saveNativePolicy[T any](path string, p T) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".native-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(p), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, path, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return local.SyncDir(dir)
}

// Local account tables can disprove a reservation, not prove one. The
// administrator also reserves the pool against NSS and other deployments.
func (p uidPool) checkAccounts(dir string) error {
	for _, name := range []string{"passwd", "group"} {
		f, err := os.Open(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		defer f.Close()
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			cols := strings.Split(scan.Text(), ":")
			if len(cols) < 4 {
				continue
			}
			for _, idx := range []int{2, 3} {
				if name == "group" && idx == 3 {
					continue
				}
				n, err := strconv.ParseUint(cols[idx], 10, 32)
				if err != nil {
					continue
				}
				id := uint32(n)
				if id >= p.First && id <= p.Last || id == p.Read && (name == "passwd" && idx == 3 || name == "group" && cols[3] != "") {
					return fmt.Errorf("reserved ID %d conflicts with a local account or group", id)
				}
			}
		}
		if err := scan.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Endpoint probes do not detect holes in a container's user namespace.
// The pool is deliberately small, so verify coverage before granting it.
func checkIDMap(path string, first, last, extra uint32) error {
	if first > last || last-first >= 4096 {
		return errors.New("invalid ID interval")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	mapped := make([]bool, last-first+1)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 {
			return fmt.Errorf("invalid ID map %s", path)
		}
		lo, e1 := strconv.ParseUint(fields[0], 10, 32)
		count, e2 := strconv.ParseUint(fields[2], 10, 32)
		if e1 != nil || e2 != nil || count == 0 {
			return fmt.Errorf("invalid ID map %s", path)
		}
		for n := max(lo, uint64(first)); n < min(lo+count, uint64(last)+1); n++ {
			mapped[n-uint64(first)] = true
		}
		if uint64(extra) >= lo && uint64(extra) < lo+count {
			extra = 0
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	for i, ok := range mapped {
		if !ok {
			return fmt.Errorf("ID %d is unmapped in %s", first+uint32(i), path)
		}
	}
	if extra != 0 {
		return fmt.Errorf("read GID %d is unmapped in %s", extra, path)
	}
	return nil
}

func (b Backend) probeNative(ctx context.Context, p uidPool) (int, error) {
	if err := trustedNodePath(filepath.Dir(b.Root)); err != nil {
		return 0, err
	}
	if err := p.checkAccounts("/etc"); err != nil {
		return 0, err
	}
	if err := checkIDMap("/proc/self/uid_map", p.First, p.Last, 0); err != nil {
		return 0, err
	}
	if err := checkIDMap("/proc/self/gid_map", p.First, p.Last, p.Read); err != nil {
		return 0, err
	}
	abi, err := landlockABI()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, id := range []uint32{p.First, p.Last} {
		s := Session{Unix: &jobIdentity{id, p.Read}, Work: filepath.Dir(b.Root)}
		cmd, err := restrictedCommandContext(ctx, s, "probe")
		if err != nil {
			return 0, err
		}
		cmd.Dir = "/"
		if out, err := cmd.CombinedOutput(); err != nil {
			return 0, fmt.Errorf("Unix probe for UID %d failed: %w: %.512s. Check the UID/GID mappings, executable access and directory traversal by group %d", id, err, out, p.Read)
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if p.First == p.Last {
			break
		}
	}
	return abi, nil
}

func (b Backend) SetupNative(ctx context.Context, o NativeOptions) (NativeReport, error) {
	report := NativeReport{Runtime: "native", Node: b.Node, Diagnostics: []string{}}
	requested, err := o.requestedPool()
	if err != nil {
		return report, err
	}
	current, exists, err := b.nativePolicy()
	if err != nil {
		return report, err
	}
	if o.GPU != "" {
		if o.AllowUnix {
			return report, errors.New("configure the CPU identity pool and GPU in separate setup calls")
		}
		if !b.physicalWorker || !fullNVIDIA.MatchString(o.GPU) {
			return report, errors.New("--allow-unix-gpu requires a physical Worker and one full GPU UUID")
		}
		if !exists {
			return report, errors.New("configure --allow-unix first, then authorize the dedicated GPU separately")
		}
	}
	if exists && o.AllowUnix && current.Pool != requested {
		return report, errors.New("Unix identity pool already configured; refusing to replace active identity assignments")
	}
	bw, err := bubblewrapAvailable(ctx)
	if err != nil {
		return report, err
	}
	if !exists && !o.AllowUnix && !bw {
		return report, errors.New("Bubblewrap unavailable and Unix isolation not enabled. See gdac help runtime setup")
	}
	if exists || o.AllowUnix {
		if exists {
			requested = current.Pool
		}
		abi, err := b.probeNative(ctx, requested)
		if err != nil {
			return report, err
		}
		if err := checkAliasParent(); err != nil {
			return report, err
		}
		ipc, err := probeIPC(ctx)
		if err != nil {
			return report, err
		}
		if exists {
			if current.IPC == ipcShm && ipc != ipcShm {
				return report, errors.New("configured private shared memory is unavailable")
			}
			ipc = current.IPC
		}
		report.IPC = ipc
		if ipc == ipcSockets {
			report.Diagnostics = append(report.Diagnostics, "Private /dev/shm unavailable. POSIX semaphores, multiprocessing queues and pools are unsupported.")
		}
		if abi < 9 {
			report.Diagnostics = append(report.Diagnostics, "Landlock ABI 8 relies on Unix permissions for external pathname sockets. Use only a trusted host.")
		}
		if !exists {
			policy := nativePolicy{IPC: ipc, Version: 1, Node: b.Node, AllowUnix: true, Pool: requested}
			if err := saveNativePolicy(b.policyPath(), policy); errors.Is(err, os.ErrExist) {
				if got, ok, e := b.nativePolicy(); e != nil || !ok || got != policy {
					return report, errors.New("concurrent native configuration change; check the local node")
				}
			} else if err != nil {
				return report, err
			} else {
				report.Changed = true
			}
		}
		report.UnixAllowed = true
		report.LandlockABI = abi
		report.UIDRange = fmt.Sprintf("%d-%d", requested.First, requested.Last)
		report.ReadGID = requested.Read
		if exists && b.physicalWorker {
			if err := b.setupGPU(ctx, current, o.GPU, &report); err != nil {
				return report, err
			}
		}
		if report.GPU == "" {
			report.Diagnostics = append(report.Diagnostics, "Unix isolation is CPU-only.")
		}
		report.Diagnostics = append(report.Diagnostics, "Reserve these IDs exclusively. Each Job keeps its UID. Restart gdacd after changing setup.")
	}
	report.Backend = "bubblewrap"
	if !bw {
		report.Backend = "unix-landlock"
	}
	return report, nil
}
