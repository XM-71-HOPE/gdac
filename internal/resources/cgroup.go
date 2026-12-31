package resources

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"gdac/internal/domain"
)

// Probe the daemon's visible hierarchy on every sample, including the
// pre-launch recheck. Limits and even membership can change between polls.
func effectiveMemory(files fs.FS) (domain.Bytes, domain.Bytes, error) {
	data, err := fs.ReadFile(files, "proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	total, avail, err := memory(string(data))
	if err != nil {
		return 0, 0, err
	}

	membership, err := fs.ReadFile(files, "proc/self/cgroup")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, 0, errors.New("cannot verify memory cgroup membership")
	}
	mounts, err := fs.ReadFile(files, "proc/self/mountinfo")
	if err != nil {
		return 0, 0, errors.New("cannot verify memory cgroup mounts")
	}
	group, err := memoryHierarchy(string(membership), string(mounts))
	if err != nil {
		return 0, 0, err
	}
	if group.dir == "" {
		return total, avail, nil
	}

	// Each ancestor has its own headroom (siblings count there too).
	// Never sum usage across levels, or subtract a parent's usage from
	// the child's limit. Cache stays charged until the kernel reclaims it.
	for dir := group.dir; ; dir = path.Dir(dir) {
		limit, used, err := group.sample(files, dir)
		if err != nil {
			return 0, 0, fmt.Errorf("unverified cgroup memory: %w", err)
		}
		if limit > 0 {
			total = min(total, limit)
			avail = min(avail, max(0, limit-used))
		}
		if dir == group.mount {
			break
		}
	}
	if after, err := fs.ReadFile(files, "proc/self/cgroup"); err != nil || !bytes.Equal(membership, after) {
		return 0, 0, errors.New("memory cgroup changed during sampling")
	}
	return total, avail, nil
}

type hierarchy struct {
	dir   string
	mount string
	v1    bool
	// Only a mount rooted at "/" may be the global cgroup v2 root.
	root bool
}

func cleanAbsolute(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && !strings.ContainsRune(p, 0) && !strings.HasSuffix(p, " (deleted)")
}

var unescapeMount = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// On hybrid systems memory can belong to only one hierarchy. An explicit
// v1 memory membership takes precedence over the unified entry.
func memoryMembership(membership string) (member string, v1 bool, err error) {
	var legacy, unified string
	for line := range strings.SplitSeq(membership, "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, ":", 3) // names may contain colons
		if _, err := strconv.ParseUint(fields[0], 10, 32); err != nil || len(fields) != 3 || !cleanAbsolute(fields[2]) {
			return "", false, errors.New("invalid cgroup membership")
		}
		switch {
		case fields[0] == "0" && fields[1] == "" && unified == "":
			unified = fields[2]
		case fields[0] == "0" || fields[1] == "":
			return "", false, errors.New("invalid unified cgroup membership")
		case slices.Contains(strings.Split(fields[1], ","), "memory"):
			if legacy != "" {
				return "", false, errors.New("ambiguous memory cgroup membership")
			}
			legacy = fields[2]
		}
	}
	if legacy != "" {
		return legacy, true, nil
	}
	return unified, false, nil
}

// Paths in /proc/self/cgroup are relative to the cgroup namespace.
// Mountinfo's root is the subtree exposed at that particular mount point.
func memoryHierarchy(membership, mounts string) (hierarchy, error) {
	member, v1, err := memoryMembership(membership)
	if err != nil {
		return hierarchy{}, err
	}
	var found hierarchy
	var best string
	for line := range strings.SplitSeq(mounts, "\n") {
		if line == "" {
			continue
		}
		before, after, ok := strings.Cut(line, " - ")
		tail := strings.Fields(after)
		if !ok || len(tail) < 3 {
			return hierarchy{}, errors.New("invalid mountinfo record")
		}
		memoryV1 := tail[0] == "cgroup" && slices.Contains(strings.Split(tail[2], ","), "memory")
		if tail[0] != "cgroup2" && !memoryV1 {
			continue
		}
		if member == "" {
			return hierarchy{}, errors.New("missing memory cgroup membership")
		}
		if v1 != memoryV1 {
			continue
		}
		fields := strings.Fields(before)
		if len(fields) < 6 {
			return hierarchy{}, errors.New("invalid cgroup mount record")
		}
		root, mount := unescapeMount.Replace(fields[3]), unescapeMount.Replace(fields[4])
		if !cleanAbsolute(root) || !cleanAbsolute(mount) {
			return hierarchy{}, errors.New("invalid cgroup mount path")
		}
		if root != "/" && member != root && !strings.HasPrefix(member, root+"/") {
			continue
		}
		// Prefer the widest visible mount, including parents that a bind
		// mount of the leaf may hide.
		if best == "" || len(root) < len(best) {
			best = root
			found = hierarchy{dir: path.Join(mount, strings.TrimPrefix(member, root)), mount: mount, v1: v1, root: root == "/"}
		}
	}
	if strings.TrimSpace(mounts) == "" || member != "" && best == "" {
		return hierarchy{}, errors.New("cannot locate memory cgroup mount")
	}
	return found, nil
}

func counter(data []byte, name string) (domain.Bytes, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 63)
	if err != nil {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return domain.Bytes(n), nil
}

// A zero result with no error denotes an unlimited level. A literal hard
// limit of zero cannot supply even a minimal physical node budget.
func (g hierarchy) sample(files fs.FS, dir string) (domain.Bytes, domain.Bytes, error) {
	limitName, usageName := "memory.max", "memory.current"
	if g.v1 {
		limitName, usageName = "memory.limit_in_bytes", "memory.usage_in_bytes"
	}
	read := func(name string) ([]byte, error) {
		return fs.ReadFile(files, strings.TrimPrefix(path.Join(dir, name), "/"))
	}
	data, err := read(limitName)
	if !g.v1 && errors.Is(err, fs.ErrNotExist) {
		// A controller may not be delegated to the leaf. Verify that the
		// directory still exists and check every parent regardless.
		_, usageErr := read(usageName)
		controllers, ctrlErr := read("cgroup.controllers")
		noController := !slices.Contains(strings.Fields(string(controllers)), "memory")
		if errors.Is(usageErr, fs.ErrNotExist) && ctrlErr == nil && (noController || g.root && dir == g.mount) {
			return 0, 0, nil
		}
	}
	if err != nil {
		return 0, 0, fmt.Errorf("cannot read %s", limitName)
	}
	if !g.v1 && strings.TrimSpace(string(data)) == "max" {
		return 0, 0, nil
	}
	limit, err := counter(data, limitName)
	if err != nil {
		return 0, 0, err
	}
	if limit == 0 {
		return 0, 0, fmt.Errorf("%s is zero", limitName)
	}
	data, err = read(usageName)
	if err != nil {
		return 0, 0, fmt.Errorf("cannot read %s", usageName)
	}
	used, err := counter(data, usageName)
	return limit, used, err
}
