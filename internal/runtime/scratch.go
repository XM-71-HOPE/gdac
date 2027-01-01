package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gdac/internal/identity"
	"golang.org/x/sys/unix"
)

// ScratchOwner comes from the durable assignment, never from a local path.
type ScratchOwner struct {
	Node, Job, Attempt, Instance string
}

type directoryID struct {
	Device  uint64
	Inode   uint64
	Created unix.StatxTimestamp
}

// The index is private to the node, outside all writable job mounts. Keep
// the original session fingerprint independent of the session it protects.
type scratchRecord struct {
	Owner     ScratchOwner
	Directory directoryID
	Work      directoryID
	Session   [32]byte
}

const pendingScratch = "scratch-pending"
const retiredScratch = ".retired-tmp"

// All destructive operations are relative to pinned directory handles.
// Refuse any redirected component, including mounts inside writable tmp.
func scratchOpen(parent int, path string, flags int) (*os.File, error) {
	resolve := uint64(unix.RESOLVE_NO_SYMLINKS)
	if parent != unix.AT_FDCWD {
		resolve |= unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV
	}
	fd, err := unix.Openat2(parent, path, &unix.OpenHow{Flags: uint64(flags | unix.O_CLOEXEC | unix.O_NONBLOCK), Resolve: resolve})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func scratchDirectory(parent *os.File, path string) (*os.File, error) {
	fd := unix.AT_FDCWD
	if parent != nil {
		fd = int(parent.Fd())
	}
	return scratchOpen(fd, path, unix.O_RDONLY|unix.O_DIRECTORY)
}

func identifyDirectory(parent *os.File, name string) (directoryID, error) {
	var st unix.Statx_t
	const fields = unix.STATX_TYPE | unix.STATX_INO | unix.STATX_BTIME
	if err := unix.Statx(int(parent.Fd()), name, unix.AT_SYMLINK_NOFOLLOW, fields, &st); err != nil {
		return directoryID{}, err
	}
	if st.Mask&fields != fields || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return directoryID{}, errors.New("cannot establish scratch directory identity")
	}
	return directoryID{unix.Mkdev(st.Dev_major, st.Dev_minor), st.Ino, st.Btime}, nil
}

func (s *Session) createScratch() error {
	parent, err := scratchDirectory(nil, filepath.Dir(s.Tmp))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(s.Tmp)
	if err := unix.Mkdirat(int(parent.Fd()), name, 0700); err != nil {
		return err
	}
	// Lack of a birth timestamp disables cleanup, not job execution.
	s.createdScratch, _ = identifyDirectory(parent, name)
	return nil
}

func (b Backend) scratchPath(o ScratchOwner, s Session) (string, error) {
	if !identity.ValidName(o.Attempt) || !identity.ValidName(o.Instance) || !identity.ValidName(o.Job) ||
		o.Node != b.Node || s.Node != b.Node || o.Job != s.Job || o.Attempt != s.Attempt {
		return "", errors.New("scratch owner mismatch")
	}
	// A read-only venv points at its shared base. Neither that base
	// nor the state of the current instance is needed for deletion.
	if !s.ReadOnly && s.Instance != filepath.Join(b.Root, "instances", o.Instance) {
		return "", errors.New("scratch instance mismatch")
	}
	work := filepath.Join("sessions", o.Attempt)
	path := filepath.Join(work, "tmp")
	switch s.Runtime {
	case "", "native", "venv":
	case "docker":
		if s.ReadOnly || !validContainerID(s.Container) {
			return "", errors.New("invalid scratch instance")
		}
		path = filepath.Join("instances", o.Instance, "scratch", o.Attempt)
	default:
		return "", errors.New("unknown scratch runtime")
	}
	if s.Work != filepath.Join(b.Root, work) || s.Outputs != filepath.Join(b.Root, "outputs", o.Job) || s.Tmp != filepath.Join(b.Root, path) {
		return "", errors.New("inconsistent scratch paths")
	}
	return path, nil
}

// TrackScratch is called exactly once on new sessions, before allowing
// commands to start. Never infer ownership of pre-upgrade directories.
func (b Backend) TrackScratch(s Session, instance string) error {
	o := ScratchOwner{b.Node, s.Job, s.Attempt, instance}
	path, err := b.scratchPath(o, s)
	if err != nil {
		return err
	}
	root, err := scratchDirectory(nil, b.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	parent, err := scratchDirectory(root, filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	id, err := identifyDirectory(parent, filepath.Base(path))
	if err != nil {
		return err
	}
	if id != s.createdScratch {
		return errors.New("scratch changed before registration")
	}
	work, err := scratchDirectory(root, filepath.Join("sessions", s.Attempt))
	if err != nil {
		return err
	}
	defer work.Close()
	workID, err := identifyDirectory(work, ".")
	if err != nil {
		return err
	}
	if err := unix.Mkdirat(int(root.Fd()), pendingScratch, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	index, err := scratchDirectory(root, pendingScratch)
	if err != nil {
		return err
	}
	defer index.Close()
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	record := scratchRecord{Owner: o, Directory: id, Work: workID, Session: sha256.Sum256(data)}
	fd, err := unix.Openat(int(index.Fd()), s.Attempt, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), s.Attempt)
	err = json.NewEncoder(f).Encode(record)
	return errors.Join(err, f.Sync(), f.Close(), index.Sync(), root.Sync())
}

// PendingScratch lists only the outstanding index, never the job's files.
func (b Backend) PendingScratch() ([]string, error) {
	index, err := scratchDirectory(nil, filepath.Join(b.Root, pendingScratch))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer index.Close()
	return index.Readdirnames(-1)
}

func readScratchRecord(parent *os.File, name string, value any) error {
	f, err := scratchOpen(int(parent.Fd()), name, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return errors.New("invalid scratch metadata")
	}
	d := json.NewDecoder(io.LimitReader(f, 16<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing scratch metadata")
	}
	return nil
}

// CleanScratch never opens a path supplied in session metadata. First
// detach into the private session directory, then verify again. A crash
// after the rename or during recursion resumes from that same directory.
func (b Backend) CleanScratch(ctx context.Context, o ScratchOwner) error {
	if !identity.ValidName(o.Attempt) || o.Node != b.Node {
		return errors.New("invalid scratch assignment")
	}
	root, err := scratchDirectory(nil, b.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	index, err := scratchDirectory(root, pendingScratch)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer index.Close()
	var record scratchRecord
	if err := readScratchRecord(index, o.Attempt, &record); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if record.Owner != o {
		return errors.New("scratch assignment changed")
	}
	work, err := scratchDirectory(root, filepath.Join("sessions", o.Attempt))
	if err != nil {
		return err
	}
	defer work.Close()
	if id, err := identifyDirectory(work, "."); err != nil || id != record.Work {
		return errors.New("scratch session directory changed")
	}
	var s Session
	if err := readScratchRecord(work, "session", &s); err != nil {
		return fmt.Errorf("session record: %w", err)
	}
	data, err := json.Marshal(s)
	if err != nil || sha256.Sum256(data) != record.Session {
		return errors.New("scratch session record changed")
	}
	path, err := b.scratchPath(o, s)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.removeAlias(); err != nil {
		return err
	}
	if err := detachScratch(root, work, path, record.Directory); err != nil {
		return err
	}
	if err := eraseScratch(ctx, work, record.Directory); err != nil {
		return err
	}
	if err := work.Sync(); err != nil {
		return err
	}
	if err := unix.Unlinkat(int(index.Fd()), o.Attempt, 0); err != nil {
		return err
	}
	return index.Sync()
}

func detachScratch(root, work *os.File, path string, want directoryID) error {
	// The original location may already belong to someone else after a crash.
	if id, err := identifyDirectory(work, retiredScratch); err == nil {
		if id != want {
			return errors.New("retired scratch identity changed")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent, err := scratchDirectory(root, filepath.Dir(path))
	// Docker instance GC may already have removed the parent.
	if errors.Is(err, os.ErrNotExist) && strings.HasPrefix(path, "instances/") {
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(path)
	id, err := identifyDirectory(parent, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if id != want {
		return errors.New("scratch directory replaced")
	}
	if err := unix.Renameat2(int(parent.Fd()), name, int(work.Fd()), retiredScratch, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return errors.Join(work.Sync(), parent.Sync())
}

func eraseScratch(ctx context.Context, work *os.File, want directoryID) error {
	tmp, err := scratchDirectory(work, retiredScratch)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer tmp.Close()
	id, err := identifyDirectory(tmp, ".")
	if err != nil || id != want {
		return errors.New("moved scratch identity changed")
	}
	if err := emptyScratch(ctx, tmp); err != nil {
		return err
	}
	if id, err := identifyDirectory(work, retiredScratch); err != nil || id != want {
		return errors.New("scratch changed during cleanup")
	}
	return unix.Unlinkat(int(work.Fd()), retiredScratch, unix.AT_REMOVEDIR)
}

func emptyScratch(ctx context.Context, dir *os.File) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := dir.Readdirnames(128)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := unix.Unlinkat(int(dir.Fd()), name, 0); err == nil || errors.Is(err, unix.ENOENT) {
				continue
			} else if !errors.Is(err, unix.EISDIR) {
				return err
			}
			child, err := scratchDirectory(dir, name)
			if err != nil {
				return err
			}
			err = emptyScratch(ctx, child)
			child.Close()
			if err != nil {
				return err
			}
			if err := unix.Unlinkat(int(dir.Fd()), name, unix.AT_REMOVEDIR); err != nil {
				return err
			}
		}
	}
}
