package packages

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

// Usage accounts for logical file lengths. In particular, sparse files
// cannot turn a small local footprint into an unbudgeted receive.
type Usage struct {
	Used      int64            `json:"used_bytes"`
	Free      int64            `json:"filesystem_available_bytes"`
	Breakdown map[string]int64 `json:"breakdown_bytes"`
}

func UsageCategories() [6]string {
	return [6]string{"packages", "staging", "outputs", "environments", "cache", "other"}
}

type inode struct{ dev, ino uint64 }

type usageScan struct {
	Usage
	links map[inode]bool
}

// Measure is called only for an explicit query or a limited receive.
// The ordered roots give hard-linked files a stable category. Manifests
// and the control store are metadata, not additional package payloads.
func Measure(ctx context.Context, dir string) (Usage, error) {
	scan := usageScan{Usage: Usage{Breakdown: map[string]int64{}}, links: map[inode]bool{}}
	for _, name := range UsageCategories() {
		scan.Breakdown[name] = 0
	}
	root, err := openRoot(dir)
	if err != nil {
		return Usage{}, err
	}
	defer root.Close()
	var stat unix.Statfs_t
	if err := unix.Fstatfs(int(root.Fd()), &stat); err != nil {
		return Usage{}, err
	}
	for _, name := range []string{"packages", "work"} {
		sub, err := openSubdir(root, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Usage{}, err
		}
		if name == "packages" {
			err = unix.Fstatfs(int(sub.Fd()), &stat)
		}
		if err == nil {
			err = scan.walk(ctx, sub, name, "")
		}
		sub.Close()
		if err != nil {
			return Usage{}, err
		}
	}
	scan.Free = math.MaxInt64
	if stat.Bsize <= 0 {
		return Usage{}, errors.New("invalid filesystem block size")
	}
	if stat.Bavail <= math.MaxInt64/uint64(stat.Bsize) {
		scan.Free = int64(stat.Bavail) * int64(stat.Bsize)
	}
	return scan.Usage, nil
}

func openSubdir(parent *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func category(root, name string) string {
	switch root + "/" + name {
	case "packages/objects":
		return "packages"
	case "packages/staging":
		return "staging"
	case "work/outputs":
		return "outputs"
	case "work/bases", "work/instances":
		return "environments"
	case "work/uv-cache":
		return "cache"
	default:
		return "other"
	}
}

func (s *usageScan) walk(ctx context.Context, dir *os.File, root, group string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := 256
		if group == "" {
			batch = -1
		}
		names, err := dir.Readdirnames(batch)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return nil
		}
		if group == "" {
			slices.Sort(names)
		}
		for _, name := range names {
			if group == "" && root == "packages" && name == "manifests" {
				continue
			}
			bucket := group
			if bucket == "" {
				bucket = category(root, name)
			}
			var st unix.Stat_t
			err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				child, err := openSubdir(dir, name)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				err = s.walk(ctx, child, root, bucket)
				child.Close()
				if err != nil {
					return err
				}
			case unix.S_IFREG:
				if st.Nlink > 1 {
					key := inode{uint64(st.Dev), uint64(st.Ino)}
					if s.links[key] {
						continue
					}
					s.links[key] = true
				}
				if st.Size < 0 || st.Size > math.MaxInt64-s.Used {
					return errors.New("storage size overflow")
				}
				s.Used += st.Size
				s.Breakdown[bucket] += st.Size
			}
		}
	}
}
