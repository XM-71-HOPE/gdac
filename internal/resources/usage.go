package resources

import (
	"context"
	"encoding/csv"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

// Only follow descendants of watchers with verified ownership. A missing
// thread list or a vanished process makes the attempt sample incomplete,
// even if the watcher itself was readable. Count a PID at most once.
func processUsage(proc fs.FS, roots map[int]string, missing map[string]bool) (map[int]string, map[string]scheduler.Usage) {
	owners := map[int]string{}
	usage := map[string]scheduler.Usage{}
	incomplete := map[string]bool{}
	ambiguous := map[string]bool{}
	for id, absent := range missing {
		if absent {
			incomplete[id] = true
			usage[id] = scheduler.Usage{}
		}
	}
	var visit func(int, string)
	visit = func(pid int, id string) {
		if prior, seen := owners[pid]; seen {
			if prior != id {
				// A racing reparent or PID reuse makes ownership ambiguous.
				ambiguous[prior], ambiguous[id] = true, true
			}
			return
		}
		owners[pid] = id
		base := strconv.Itoa(pid)
		u := usage[id]
		b, ok := pss(proc, base+"/smaps_rollup")
		if !ok || b > math.MaxInt64-u.RAM {
			incomplete[id] = true
		} else {
			u.RAM += b
		}
		usage[id] = u
		threads, err := fs.ReadDir(proc, base+"/task")
		if err != nil || len(threads) == 0 {
			incomplete[id] = true
			return
		}
		hasChild := false
		for _, thread := range threads {
			data, err := fs.ReadFile(proc, base+"/task/"+thread.Name()+"/children")
			if err != nil {
				incomplete[id] = true
				continue
			}
			for _, part := range strings.Fields(string(data)) {
				child, err := strconv.Atoi(part)
				if err != nil || child <= 0 {
					incomplete[id] = true
					continue
				}
				hasChild = true
				visit(child, id)
			}
		}
		if _, watcher := roots[pid]; watcher && !hasChild {
			incomplete[id] = true
		}
	}
	for _, pid := range slices.Sorted(maps.Keys(roots)) {
		if _, seen := usage[roots[pid]]; !seen {
			usage[roots[pid]] = scheduler.Usage{}
		}
		visit(pid, roots[pid])
	}
	if len(ambiguous) > 0 {
		maps.DeleteFunc(owners, func(_ int, id string) bool { return ambiguous[id] })
	}
	for id, u := range usage {
		switch {
		case ambiguous[id]:
			u = scheduler.Usage{RAMStatus: scheduler.RAMUnknown}
		case !incomplete[id]:
			u.RAMStatus = scheduler.RAMComplete
		case u.RAM > 0:
			u.RAMStatus = scheduler.RAMPartial
			u.RAMLowerBound, u.RAM = u.RAM, 0
		default:
			u.RAMStatus = scheduler.RAMUnknown
		}
		usage[id] = u
	}
	return owners, usage
}

func pss(proc fs.FS, path string) (domain.Bytes, bool) {
	f, err := proc.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit || data[len(data)-1] != '\n' {
		return 0, false
	}
	var value domain.Bytes
	var found bool
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "Pss:") {
			continue
		}
		fields := strings.Fields(line)
		if found || len(fields) != 3 || fields[0] != "Pss:" || fields[2] != "kB" {
			return 0, false
		}
		n, err := strconv.ParseUint(fields[1], 10, 50)
		if err != nil {
			return 0, false
		}
		value, found = domain.Bytes(n)*domain.KiB, true
	}
	return value, found
}

func attributeCards(text string, owners map[int]string, usage map[string]scheduler.Usage) {
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = 3
	for {
		line, err := r.Read()
		if err != nil {
			return
		}
		pid, err := strconv.Atoi(line[1])
		if err != nil {
			continue
		}
		id, ok := owners[pid]
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(line[2], 10, 40)
		if err != nil {
			continue
		}
		u := usage[id]
		if u.VRAM == nil {
			u.VRAM = map[string]domain.Bytes{}
		}
		u.VRAM[line[0]] += domain.Bytes(n) * domain.MiB
		usage[id] = u
	}
}

// Attribute leaves unknown consumption in the measured node total. Only a
// matching live attempt in the same snapshot gets credit during scheduling.
func Attribute(ctx context.Context, roots map[int]string, incomplete map[string]bool) map[string]scheduler.Usage {
	if len(roots) == 0 && len(incomplete) == 0 {
		return nil
	}
	owners, usage := processUsage(os.DirFS("/proc"), roots, incomplete)
	if len(owners) == 0 {
		return usage
	}
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-compute-apps=gpu_uuid,pid,used_memory", "--format=csv,noheader,nounits").Output()
	if err == nil {
		attributeCards(string(b), owners, usage)
	}
	return usage
}
