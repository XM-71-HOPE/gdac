package packages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

type Store struct {
	// Optional, local-only finalization of newly received content. Never
	// applies to registered links, published outputs or intact objects.
	PrepareObject func(staging string) error
	Root          string

	// Called under the same lock as repair and installation. Never cache
	// the limit or a usage snapshot across concurrent import/transfer calls.
	Admit func(context.Context, int64) error
	mu    sync.Mutex
}

func (s *Store) Path(digest string) string {
	if !DigestOK(digest) {
		return ""
	}
	return filepath.Join(s.Root, "objects", digest)
}

type Integrity string

const (
	Healthy   Integrity = "healthy"
	Missing   Integrity = "missing"
	Corrupted Integrity = "corrupted"
	Unknown   Integrity = "unknown"
)

func (i Integrity) Broken() bool { return i == Missing || i == Corrupted }

// Check distinguishes a missing object from an inaccessible store. Errors
// during traversal (including ENOENT in a changing tree) are inconclusive.
func Check(path, digest string) (Integrity, error) {
	if !DigestOK(digest) {
		return Unknown, errors.New("invalid package digest")
	}
	parent, err := openRoot(filepath.Dir(path))
	if err != nil {
		return Unknown, err
	}
	var info unix.Stat_t
	err = unix.Fstatat(int(parent.Fd()), filepath.Base(path), &info, unix.AT_SYMLINK_NOFOLLOW)
	parent.Close()
	if errors.Is(err, unix.ENOENT) {
		return Missing, errors.New("package directory missing")
	}
	if err != nil {
		return Unknown, err
	}
	m, err := Scan(path)
	if err != nil {
		return Unknown, err
	}
	got, _, err := m.Identify()
	if err != nil {
		return Unknown, err
	}
	if got != digest {
		return Corrupted, fmt.Errorf("manifest mismatch: expected %s, found %s", digest, got)
	}
	return Healthy, nil
}

func Verify(path, digest string) error {
	_, err := Check(path, digest)
	return err
}

type Fetch func(index int, e Entry) (io.ReadCloser, error)

func (s *Store) Import(path string, m Manifest, digest string) error {
	return s.ImportContext(context.Background(), path, m, digest)
}

func (s *Store) ImportContext(ctx context.Context, path string, m Manifest, digest string) error {
	return s.ReceiveContext(ctx, m, digest, func(_ int, e Entry) (io.ReadCloser, error) { return OpenFile(path, e) })
}

// Receive exposes content only after the entire staged tree passes a second
// scan. An interrupted fetch leaves verified files for the next attempt.
func (s *Store) Receive(m Manifest, digest string, fetch Fetch) error {
	return s.ReceiveContext(context.Background(), m, digest, fetch)
}

func (s *Store) ReceiveContext(ctx context.Context, m Manifest, digest string, fetch Fetch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	actual, _, err := m.Identify()
	if err != nil || actual != digest {
		return errors.New("manifest does not match requested digest")
	}
	dst := s.Path(digest)
	if Verify(dst, digest) == nil {
		return nil
	}
	staging := filepath.Join(s.Root, "staging", digest)
	if err := os.MkdirAll(staging, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(staging)
	if err != nil {
		return err
	}
	defer root.Close()
	var need int64
	var missing []int
	for i, e := range m {
		if e.Dir {
			continue
		}
		if intact(staging, e) {
			continue
		}
		missing = append(missing, i)
		// receiveFile unlinks an incomplete staging file before replacing
		// it. Credit at most its own payload, never a link to another copy.
		extra := e.Size
		if info, err := root.Lstat(e.Path); err == nil && info.Mode().IsRegular() {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink == 1 {
				extra -= min(extra, info.Size())
			}
		}
		need += extra
	}
	if s.Admit != nil && need > 0 {
		if err := s.Admit(ctx, need); err != nil {
			return err
		}
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(staging, &stat); err != nil {
		return err
	}
	free := stat.Bavail * uint64(stat.Bsize)
	if uint64(need) > free {
		return fmt.Errorf("insufficient disk space: need %d more bytes", uint64(need)-free)
	}
	for _, e := range m {
		if e.Dir {
			if err := root.MkdirAll(e.Path, 0700); err != nil {
				return err
			}
		}
	}
	for _, i := range missing {
		e := m[i]
		r, err := fetch(i, e)
		if err != nil {
			return err
		}
		err = receiveFile(root, e, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	if err := Verify(staging, digest); err != nil {
		return err
	}
	if s.PrepareObject != nil {
		if err := s.PrepareObject(staging); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(dst); err == nil {
		// Keep the damaged copy until an operator can inspect it.
		bad, err := os.MkdirTemp(s.Root, "damaged-")
		if err != nil {
			return err
		}
		if err := os.Rename(dst, filepath.Join(bad, digest)); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(staging, dst); err != nil {
		return err
	}
	return local.SyncDir(filepath.Dir(dst))
}

func intact(root string, e Entry) bool {
	f, err := OpenFile(root, e)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || (info.Mode()&0111 != 0) != e.Executable {
		return false
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && hex.EncodeToString(h.Sum(nil)) == e.Hash
}

func receiveFile(root *os.Root, e Entry, r io.Reader) error {
	// Never truncate an existing object, even if a staging entry is a link.
	if err := root.Remove(e.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	mode := os.FileMode(0600)
	if e.Executable {
		mode = 0700
	}
	f, err := root.OpenFile(e.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.CopyN(io.MultiWriter(f, h), r, e.Size)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != e.Hash {
		return fmt.Errorf("checksum mismatch for %q", e.Path)
	}
	return nil
}

// DeleteManaged never follows a replica's registered external path.
func (s *Store) DeleteManaged(digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.Path(digest)
	if path == "" {
		return errors.New("invalid package digest")
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	return local.SyncDir(filepath.Dir(path))
}
