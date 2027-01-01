package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
	"golang.org/x/sys/unix"
)

// The administrator reserves these local IDs exclusively for one node.
// No account creation, automatic reuse or remote credential selection.
type uidPool struct {
	First, Last, Read uint32
}
type jobIdentity struct {
	UID  uint32
	Read uint32
}

func (p uidPool) validate() error {
	if p.First < 10000 || p.Last < p.First || p.Last > 65533 || p.Last-p.First >= 4096 || p.Read < 10000 || p.Read > 65533 || p.Read >= p.First && p.Read <= p.Last {
		return errors.New("reserve 1 to 4096 unused UID/GID pairs and a separate read group in 10000..65533")
	}
	return nil
}

func (b Backend) identities() (uidPool, error) {
	p := uidPool{b.UnixFirst, b.UnixLast, b.UnixReadGID}
	if p == (uidPool{}) {
		p = uidPool{45000, 49095, 44999}
	}
	return p, p.validate()
}

// Both execution and managed storage require the same trusted node path.
func (b Backend) localPool() (uidPool, error) {
	if !b.AllowUnsandboxed {
		return uidPool{}, errors.New("unsandboxed execution disabled")
	}
	p, err := b.identities()
	if err != nil {
		return p, err
	}
	dir := filepath.Dir(b.Root)
	if filepath.Base(b.Root) != "work" || b.Root != filepath.Join(dir, "work") {
		return p, errors.New("invalid node work path")
	}
	if err := CheckUnixNodePath(dir); err != nil {
		return p, err
	}
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return p, err
	}
	private := st.Mode&07777 == 0700 && (st.Gid == 0 || st.Gid == p.Read)
	traversable := st.Mode&07777 == 0710 && st.Gid == p.Read
	if !private && !traversable {
		return p, errors.New("unexpected node directory permissions")
	}
	return p, nil
}

func (b Backend) pool() (uidPool, error) {
	p, err := b.localPool()
	if err != nil {
		return p, err
	}
	if err := p.checkAccounts("/etc"); err != nil {
		return p, err
	}
	if err := checkIDMap("/proc/self/uid_map", p.First, p.Last, 0); err != nil {
		return p, err
	}
	if err := checkIDMap("/proc/self/gid_map", p.First, p.Last, p.Read); err != nil {
		return p, err
	}
	return p, nil
}

var leaseMu sync.Mutex

func (b Backend) lease(job string, p uidPool) (*jobIdentity, error) {
	leaseMu.Lock()
	defer leaseMu.Unlock()
	dir := filepath.Join(b.Root, "identities")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	// The daemon lock serializes node owners. Leave a permanent claim even
	// after instance GC. Unknown processes must never inherit a later Job's UID.
	var free uint32
	for n := p.First; n <= p.Last; n++ {
		var owner string
		e := local.Read(filepath.Join(dir, strconv.Itoa(int(n))), &owner)
		if errors.Is(e, os.ErrNotExist) {
			if free == 0 {
				free = n
			}
		} else if e != nil {
			return nil, e
		} else if owner == job {
			return &jobIdentity{n, p.Read}, nil
		}
	}
	if free == 0 {
		return nil, errors.New("reserved Unix identity pool exhausted; existing IDs cannot be reused")
	}
	if err := local.Write(filepath.Join(dir, strconv.Itoa(int(free))), job); err != nil {
		return nil, err
	}
	return &jobIdentity{free, p.Read}, nil
}

func (b Backend) checkLease(job string, who *jobIdentity) error {
	p, err := b.pool()
	if err != nil {
		return err
	}
	if who == nil || who.UID < p.First || who.UID > p.Last || who.Read != p.Read {
		return errors.New("Unix identity outside configured range")
	}
	return b.checkOwner(job, who)
}

func (b Backend) checkOwner(job string, who *jobIdentity) error {
	var owner string
	if err := local.Read(filepath.Join(b.Root, "identities", strconv.Itoa(int(who.UID))), &owner); err != nil || owner != job {
		return errors.New("missing or inconsistent Unix identity lease")
	}
	return nil
}

// A previously sandboxed instance or session must never resume as an
// unsandboxed command. Legacy records used the plain payload digest.
func unixBinding(data []byte) [32]byte {
	return sha256.Sum256(append([]byte("gdac-unsandboxed-v1\x00"), data...))
}

// Independent, root-owned record. Never interpret a missing identity in
// a damaged or older instance file as permission to use another backend.
func (i Instance) save(dir string) error {
	if i.Unix != nil {
		payload, err := json.Marshal(i)
		if err != nil {
			return err
		}
		if err := local.Write(filepath.Join(dir, "unix-binding"), unixBinding(payload)); err != nil {
			return err
		}
	}
	return local.Write(filepath.Join(dir, "instance"), i)
}

func (i Instance) checkSeal(dir string) error {
	path := filepath.Join(dir, "unix-binding")
	if i.Unix == nil {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("instance lost its Unix isolation binding")
		}
		return nil
	}
	payload, err := json.Marshal(i)
	if err != nil {
		return err
	}
	var sum [32]byte
	if err := local.Read(path, &sum); err != nil || sum != unixBinding(payload) {
		return errors.New("inconsistent Unix instance binding")
	}
	return nil
}

// CanExecute checks both the original binding and the current local
// authorization. An administrator may have revoked it between commands.
func (b Backend) CanExecute(s Session) error {
	if err := b.checkBinding(s); err != nil {
		return err
	}
	if s.Unix == nil {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(s.Work, ".control", "closed")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("Unix session closed or inaccessible")
	}
	return b.checkLease(s.Job, s.Unix)
}

// Ending an existing session needs its binding but no new launch authority.
func (b Backend) checkBinding(s Session) error {
	if !identity.ValidName(s.Attempt) || s.Node != b.Node {
		return errors.New("invalid session identity")
	}
	control := filepath.Join(b.Root, "sessions", s.Attempt, ".control")
	if s.Unix == nil {
		if _, err := os.Lstat(control); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot exclude existing Unix isolation binding")
		}
		return nil
	}
	if err := b.validateSession(s); err != nil {
		return err
	}
	buf, err := json.Marshal(s)
	if err != nil {
		return err
	}
	var saved [32]byte
	if err := local.Read(filepath.Join(control, "binding"), &saved); err != nil || saved != unixBinding(buf) {
		return errors.New("missing or inconsistent Unix session binding")
	}
	return nil
}

func (b Backend) validateSession(s Session) error {
	if s.Unix == nil {
		return errors.New("missing Unix identity")
	}
	if !identity.ValidName(s.Job) || !identity.ValidName(s.Attempt) || s.Node != b.Node || s.Work != filepath.Join(b.Root, "sessions", s.Attempt) || s.Outputs != filepath.Join(b.Root, "outputs", s.Job) || s.Tmp != filepath.Join(s.Work, "tmp") || s.Runtime != "" && s.Runtime != "native" && s.Runtime != "venv" {
		return errors.New("invalid Unix session binding")
	}
	return b.checkOwner(s.Job, s.Unix)
}

// Only allow fixed, daemon-owned directory components. No external root,
// input, user-created file or arbitrary ancestor is changed by this helper.
func grantDirectory(path string, gid uint32, mode uint32) error {
	d, err := scratchDirectory(nil, path)
	if err != nil {
		return err
	}
	defer d.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(d.Fd()), &st); err != nil {
		return err
	}
	if st.Uid != 0 || st.Gid != 0 && st.Gid != gid || st.Mode&0007 != 0 {
		return fmt.Errorf("unsafe managed directory %s", path)
	}
	if st.Gid == gid && st.Mode&07777 == mode {
		return nil
	}
	if st.Mode&07777 != 0700 {
		return fmt.Errorf("unexpected permissions on %s", path)
	}
	if err := d.Chown(-1, int(gid)); err != nil {
		return err
	}
	return d.Chmod(os.FileMode(mode))
}

func (b Backend) chooseIsolation(ctx context.Context, i *Instance, dir string) error {
	var old Instance
	if err := local.Read(filepath.Join(dir, "instance"), &old); err == nil {
		// Existing instances never migrate, even when a new backend is available.
		if old.Job != i.Job || old.ID != i.ID {
			return errors.New("instance identity mismatch")
		}
		if err := old.checkSeal(dir); err != nil {
			return err
		}
		i.Unix = old.Unix
		if i.Unix != nil {
			return b.checkLease(i.Job, i.Unix)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	available, err := bubblewrapAvailable(ctx)
	if err != nil {
		return err
	}
	if available {
		return nil
	}
	p, err := b.pool()
	if err != nil {
		return fmt.Errorf("Bubblewrap unavailable; %w", err)
	}
	// Only GDAC's own private directory is opened for group search.
	// Administrators retain responsibility for traversal of its parents.
	if err := grantDirectory(filepath.Dir(b.Root), p.Read, 0710); err != nil {
		return err
	}
	if err := os.MkdirAll(b.Root, 0700); err != nil {
		return err
	}
	for _, dir := range []string{b.Root, filepath.Join(b.Root, "instances"), filepath.Join(b.Root, "bases"), filepath.Join(b.Root, "outputs"), filepath.Join(b.Root, "sessions")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := grantDirectory(dir, p.Read, 0710); err != nil {
			return err
		}
	}
	who, err := b.lease(i.Job, p)
	if err != nil {
		return err
	}
	i.Unix = who
	if err := b.exposeObjects(*i); err != nil {
		return err
	}
	// A mapping error is a local preparation failure, never an integrity verdict.
	probe := Session{Unix: who, Job: i.Job, Node: b.Node, Work: b.Root, Inputs: i.Inputs}
	cmd, err := restrictedCommandContext(ctx, probe, "check")
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Unix identity %d cannot map the environment or inputs (check directory search and group read access): %w: %.1024s", who.UID, err, out)
	}
	return nil
}

func (b Backend) mapSession(s Session) error {
	if err := b.validateSession(s); err != nil {
		return err
	}
	inputs := filepath.Join(s.Work, "inputs")
	if err := os.Mkdir(inputs, 0700); err != nil {
		return err
	}
	for alias, path := range s.Inputs {
		if !identity.ValidName(alias) || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
			return errors.New("invalid input path")
		}
		if err := os.Symlink(path, filepath.Join(inputs, alias)); err != nil {
			return err
		}
	}
	if err := os.Symlink(s.Outputs, filepath.Join(s.Work, "outputs")); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(s.Work, ".control"), 0700); err != nil {
		return err
	}
	for _, dir := range []string{inputs, s.Work} {
		if err := grantDirectory(dir, s.Unix.UID, 0750); err != nil {
			return err
		}
	}
	for _, dir := range []string{s.Outputs, s.Tmp} {
		if err := grantDirectory(dir, s.Unix.UID, 0770); err != nil {
			return err
		}
	}
	buf, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return local.Write(filepath.Join(s.Work, ".control", "binding"), unixBinding(buf))
}

// PrepareObject grants read access to new GDAC data before it enters
// the object store. Never retag an existing replica at Job startup.
func (b Backend) PrepareObject(stage string) error {
	if !b.AllowUnsandboxed || os.Geteuid() != 0 {
		return nil
	}
	store := filepath.Join(filepath.Dir(b.Root), "packages")
	if !packages.DigestOK(filepath.Base(stage)) || filepath.Dir(stage) != filepath.Join(store, "staging") {
		return errors.New("unexpected package staging path")
	}
	// Receiving an object does not require an executable UID or an entire
	// mapped pool. If we cannot vouch for the read group, install privately.
	// A retry may contain group-readable files from an interrupted install.
	pool, err := b.localPool()
	if err != nil || pool.checkReadGroup("/etc", "/proc/self/gid_map") != nil {
		return readGroupTree(stage, 0, false)
	}
	return readGroupTree(stage, pool.Read, false)
}

// Only the content-addressed store is owned by GDAC. Do not chown links,
// in-place publications, arbitrary node paths or host ancestors.
func (b Backend) exposeObjects(i Instance) error {
	if len(i.Managed) == 0 {
		return nil
	}
	store := packages.Store{Root: filepath.Join(filepath.Dir(b.Root), "packages")}
	for alias, digest := range i.Managed {
		if !packages.DigestOK(digest) || i.Inputs[alias] != store.Path(digest) {
			return errors.New("unrecognized managed package location")
		}
	}
	for _, parent := range []string{store.Root, filepath.Join(store.Root, "objects")} {
		if err := grantDirectory(parent, i.Unix.Read, 0710); err != nil {
			return err
		}
	}
	return nil
}
