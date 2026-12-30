// Package packages manages immutable content and references to user-owned
// directories. No path supplied by a peer can select a file outside a package.
package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"gdac/internal/domain"
	"golang.org/x/sys/unix"
)

type Entry struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Hash       string `json:"sha256,omitempty"`
	Dir        bool   `json:"dir,omitempty"`
	Executable bool   `json:"executable,omitempty"`
}

type Manifest []Entry

func DigestOK(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil && strings.ToLower(s) == s
}

// The limit applies to the canonical JSON that is hashed, not framing,
// the stored newline, or the aggregate file sizes. Verification and export
// of existing records do not impose a new admission policy.
const MaxManifestBytes = 128 << 20

var ErrManifestTooLarge = errors.New("package manifest exceeds 128 MiB; split the package into smaller packages")

func checkManifestSize(n, limit int) error {
	if limit > 0 && n > limit {
		return ErrManifestTooLarge
	}
	return nil
}

func (m Manifest) Identify() (string, int64, error) { return m.identify(0) }
func (m Manifest) IdentifyForRegistration() (string, int64, error) {
	return m.identify(MaxManifestBytes)
}

func (m Manifest) identify(limit int) (string, int64, error) {
	var size int64
	seen := map[string]bool{".": true}
	last := ""
	for _, e := range m {
		parent := filepath.Dir(e.Path)
		if !utf8.ValidString(e.Path) || !fs.ValidPath(e.Path) || e.Path == "." || strings.ContainsAny(e.Path, "\x00\\") ||
			e.Path <= last || !seen[parent] || e.Size < 0 || e.Size > math.MaxInt64-size {
			return "", 0, fmt.Errorf("invalid manifest path, order or size at %q", e.Path)
		}
		if (e.Dir && (e.Hash != "" || e.Size != 0 || e.Executable)) || (!e.Dir && !DigestOK(e.Hash)) {
			return "", 0, fmt.Errorf("invalid manifest entry %q", e.Path)
		}
		last = e.Path
		seen[e.Path] = e.Dir
		size += e.Size
	}
	data, err := json.Marshal(m)
	if err != nil {
		return "", 0, err
	}
	if err := checkManifestSize(len(data), limit); err != nil {
		return "", 0, err
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]), size, nil
}

// openBeneath rejects links in every component, even if a directory is
// exchanged while a transfer is running. Only normal files are streamed.
func openBeneath(root *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat2(int(root.Fd()), name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func OpenFile(dir string, e Entry) (*os.File, error) {
	root, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := openBeneath(root, e.Path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != e.Size {
		f.Close()
		return nil, fmt.Errorf("content changed at %q", e.Path)
	}
	return f, nil
}

func openRoot(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("expected a clean absolute directory path")
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_DIRECTORY, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func Scan(path string) (Manifest, error) {
	root, err := openRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	m := Manifest{}
	var walk func(*os.File, string) error
	walk = func(dir *os.File, prefix string) error {
		entries, err := dir.ReadDir(-1)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := filepath.Join(prefix, e.Name())
			if e.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symbolic link %q not allowed", name)
			}
			if !e.Type().IsRegular() && !e.IsDir() {
				return fmt.Errorf("unsupported entry %q", name)
			}
			f, err := openBeneath(root, name)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			info, err := f.Stat()
			if err != nil {
				f.Close()
				return err
			}
			item := Entry{Path: name, Dir: info.IsDir()}
			if item.Dir {
				err = walk(f, name)
			} else if !info.Mode().IsRegular() {
				err = fmt.Errorf("invalid entry %q", name)
			} else {
				item.Executable = info.Mode()&0111 != 0
				h := sha256.New()
				item.Size, err = io.Copy(h, f)
				item.Hash = hex.EncodeToString(h.Sum(nil))
				if item.Size != info.Size() {
					err = fmt.Errorf("changed while reading %q", name)
				}
			}
			f.Close()
			if err != nil {
				return err
			}
			m = append(m, item)
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return nil, err
	}
	slices.SortFunc(m, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return m, nil
}

func ParseRef(ref string) (string, string, error) {
	name, v, ok := strings.Cut(ref, "@")
	if !ok || !domain.PackageName(name) || !domain.ValidVersion(v) {
		return "", "", fmt.Errorf("expected name@major.minor.patch with optional -prerelease, got %q", ref)
	}
	return name, v, nil
}

// ReadSmall reads an optional observation from a writable job directory.
// A link, named pipe or oversized file cannot block the sampling loop.
func ReadSmall(dir, name string, limit int64) ([]byte, error) {
	root, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := openBeneath(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected small regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("file size changed")
	}
	return data, err
}
