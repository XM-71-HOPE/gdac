package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// Roots are a host ACL. Never accept edits from the network or include the
// surrounding node configuration in a response. An explicit [] revokes even
// the implicit inbox on subsequent boots.
type PackageRoot struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}
type PackageRoots []PackageRoot

const RootsFile = "package-roots.json"

func LockRoots(dir string, edit bool) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	mode := unix.LOCK_SH
	if edit {
		mode = unix.LOCK_EX
	}
	if err := unix.Flock(int(f.Fd()), mode|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("package roots are busy, retry: %w", err)
	}
	return f, nil
}
func Within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func RootPath(path string) bool {
	return filepath.IsAbs(path) && path != "/" && filepath.Clean(path) == path && utf8.ValidString(path) && len(path) <= 4096 && strings.IndexFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) < 0
}
func ValidRoot(dir, path string) bool {
	if !RootPath(path) {
		return false
	}
	if path == filepath.Join(dir, "inbox") {
		return true
	}
	private := dir
	if filepath.Base(filepath.Dir(dir)) == "nodes" {
		private = filepath.Dir(filepath.Dir(dir))
	}
	return !Within(private, path) && !Within(path, private)
}
func (roots PackageRoots) Allows(path string) bool {
	return RootPath(path) && slices.ContainsFunc(roots, func(r PackageRoot) bool { return Within(r.Path, path) })
}

func ReadRoots(dir string, legacy []string) (PackageRoots, error) {
	var roots PackageRoots
	path := filepath.Join(dir, RootsFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		roots = PackageRoots{{filepath.Join(dir, "inbox"), "inbox"}}
		for _, path := range legacy {
			path = strings.TrimRight(path, "/")
			if ValidRoot(dir, path) && !roots.Has(path) {
				roots = append(roots, PackageRoot{path, "link_roots"})
			}
		}
		return roots, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("package roots must be a regular file")
	}
	if err := local.Read(path, &roots); err != nil {
		return nil, err
	}
	if roots == nil {
		return nil, errors.New("invalid package roots file")
	}
	for i, r := range roots {
		if !ValidRoot(dir, r.Path) || roots[:i].Has(r.Path) || (r.Source != "local" && r.Source != "link_roots" && r.Source != "inbox") || r.Source == "inbox" && r.Path != filepath.Join(dir, "inbox") {
			return nil, errors.New("invalid package root record")
		}
	}
	return roots, nil
}
func (roots PackageRoots) Has(path string) bool {
	return slices.ContainsFunc(roots, func(r PackageRoot) bool { return r.Path == path })
}

// Opening the whole path with NO_SYMLINKS also checks intermediate components.
// Repeat it on every use: an approved directory can be replaced later.
func CheckRootDir(path string) error {
	if !RootPath(path) {
		return errors.New("expected a clean absolute directory path")
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return fmt.Errorf("expected a directory without symbolic links: %w", err)
	}
	return unix.Close(fd)
}
