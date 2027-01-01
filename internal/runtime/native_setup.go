package runtime

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Availability keeps local evidence for existing instances separately from
// the preferred backend advertised for new work. It grants no execution rights.
type Availability struct {
	Preferred string
	unixReady bool
}

func (a Availability) Supports(i Instance) bool {
	switch i.Env.Runtime {
	case "", "native", "venv":
		if i.Unix != nil {
			return a.Preferred == "unix" || a.unixReady
		}
		return a.Preferred == "bubblewrap"
	case "docker":
		return a.Preferred == "docker"
	}
	return false
}

// Probe reports the default for new work.
func (b Backend) Probe(ctx context.Context, name string) (string, error) {
	a, err := b.ProbeAvailability(ctx, name)
	return a.Preferred, err
}

// ProbeAvailability is a read-only, bounded check of the built-in runtime. It neither
// prepares an instance nor allocates an identity. Errors are shared with
// other nodes, so never include command output, local paths or IDs.
func (b Backend) ProbeAvailability(ctx context.Context, name string) (Availability, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	switch name {
	case "docker":
		// Match the daemon's Docker context, including a rootless socket.
		// Container creation and image inspection use that same environment.
		cmd := exec.CommandContext(ctx, "docker", "version", "--format", "{{.Server.Version}}")
		if err := cmd.Run(); err != nil {
			return Availability{}, errors.New("Docker CLI or engine unavailable")
		}
		return Availability{Preferred: "docker"}, nil
	case "native", "venv":
	default:
		return Availability{}, errors.New("unknown runtime")
	}
	var uv string
	if name == "venv" {
		path, err := exec.LookPath("uv")
		if err != nil || !filepath.IsAbs(path) {
			return Availability{}, errors.New("uv executable unavailable")
		}
		uv = path
	}
	ok, err := bubblewrapAvailable(ctx)
	if err != nil {
		return Availability{}, errors.New("Bubblewrap check failed")
	}
	if ok {
		// An existing Unix instance may still need its original backend.
		// Check it on the same refresh without changing the preference.
		a := Availability{Preferred: "bubblewrap"}
		if b.AllowUnsandboxed {
			a.unixReady = b.probeUnix(ctx, uv) == nil
		}
		return a, nil
	}
	if err := b.probeUnix(ctx, uv); err != nil {
		return Availability{}, err
	}
	return Availability{Preferred: "unix"}, nil
}

func (b Backend) probeUnix(ctx context.Context, uv string) error {
	if !b.AllowUnsandboxed {
		return errors.New("Bubblewrap unavailable and unsandboxed execution disabled")
	}
	if os.Geteuid() != 0 {
		return errors.New("Unix execution requires gdacd running as root")
	}
	p, err := b.pool()
	if err != nil {
		return errors.New("unsafe node directory or unavailable Unix identities")
	}
	if err := checkAliasParent(); err != nil {
		return errors.New("Unix execution requires a protected temporary directory")
	}
	// The daemon will grant search permission on its own node directory
	// when it prepares the first job. Its ancestors must already work.
	parent := filepath.Dir(filepath.Dir(b.Root))
	for _, uid := range []uint32{p.First, p.Last} {
		s := Session{Unix: &jobIdentity{uid, p.Read}, Work: parent, Instance: uv}
		cmd, err := restrictedCommandContext(ctx, s, "probe")
		if err != nil {
			return errors.New("cannot create Unix execution helper")
		}
		var diagnostic limitedDiagnostic
		cmd.Stderr = &diagnostic
		if err := cmd.Run(); err != nil {
			var pathErr *os.PathError
			if errors.As(err, &pathErr) && errors.Is(err, os.ErrPermission) {
				return errors.New("Job UID cannot traverse node parent or executable path. Keep both outside private home directories")
			}
			return unixProbeError(diagnostic.String())
		}
		if p.First == p.Last {
			break
		}
	}
	return nil
}

// Only relay fixed descriptions. The helper's raw stderr can contain paths
// and other local details that must not appear in the fleet inventory.
func unixProbeError(detail string) error {
	switch {
	case strings.HasPrefix(detail, "close_range:"):
		if strings.Contains(detail, "descriptor fallback:") {
			return errors.New("Unix close_range unavailable and /proc/self/fd or fcntl could not verify FD_CLOEXEC")
		}
		return errors.New("Unix close_range failed to set FD_CLOEXEC")
	case strings.HasPrefix(detail, "PR_SET_NO_NEW_PRIVS:"):
		return errors.New("Unix prctl(PR_SET_NO_NEW_PRIVS) failed")
	case strings.HasPrefix(detail, "PR_SET_DUMPABLE:"):
		return errors.New("Unix prctl(PR_SET_DUMPABLE) failed")
	case strings.HasPrefix(detail, "Unix credentials:"):
		return errors.New("Unix identity, group or capability verification failed")
	default:
		return errors.New("Unix identity cannot start the runtime or traverse the node parent")
	}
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
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append(baseArgs(), "/bin/true")...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	var out limitedDiagnostic
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 100 * time.Millisecond
	err = cmd.Run()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		reason := strings.ToLower(out.String())
		if strings.Contains(reason, "namespace") && (strings.Contains(reason, "operation not permitted") ||
			strings.Contains(reason, "permission denied") || strings.Contains(reason, "no permissions to create") ||
			strings.Contains(reason, "not enabled") || strings.Contains(reason, "does not allow")) {
			return false, nil
		}
	}
	return false, fmt.Errorf("Bubblewrap preflight failed: %w: %.512s", err, out.String())
}

// CheckUnixNodePath requires an administrator-owned path. A sticky
// root-owned /tmp may hold a private test deployment. Never chmod it.
func CheckUnixNodePath(dir string) error {
	if os.Geteuid() != 0 {
		return errors.New("Unix execution requires gdacd running as root")
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" || dir == "/root" {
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
	var st unix.Stat_t
	if err := unix.Lstat(filepath.Join(dir, "config.json"), &st); err != nil {
		return err
	}
	if st.Mode != unix.S_IFREG|0600 || st.Uid != 0 || st.Nlink != 1 {
		return errors.New("expected a private root-owned node configuration")
	}
	return nil
}

// Local account tables can disprove a reservation, not prove one. The
// administrator also reserves the pool against NSS and other deployments.
func (p uidPool) checkAccounts(dir string) error {
	return p.checkReservations(dir, false)
}

func (p uidPool) checkReadGroup(dir, gidMap string) error {
	if err := p.validate(); err != nil {
		return err
	}
	if err := p.checkReservations(dir, true); err != nil {
		return err
	}
	return checkIDMap(gidMap, p.Read, p.Read, 0)
}

func (p uidPool) checkReservations(dir string, groupOnly bool) error {
	for _, name := range []string{"passwd", "group"} {
		f, err := os.Open(filepath.Join(dir, name))
		if !groupOnly && errors.Is(err, os.ErrNotExist) {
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
				if groupOnly && strings.TrimSpace(scan.Text()) != "" && !strings.HasPrefix(scan.Text(), "#") {
					return errors.New("cannot verify local group membership")
				}
				continue
			}
			for _, idx := range []int{2, 3} {
				if name == "group" && idx == 3 || groupOnly && name == "passwd" && idx == 2 {
					continue
				}
				n, err := strconv.ParseUint(cols[idx], 10, 32)
				if err != nil {
					if groupOnly {
						return errors.New("cannot verify local group ID")
					}
					continue
				}
				id := uint32(n)
				if !groupOnly && id >= p.First && id <= p.Last || id == p.Read && (name == "passwd" && idx == 3 || name == "group" && cols[3] != "") {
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
