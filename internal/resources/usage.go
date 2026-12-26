package resources

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

// Only follow children of a watcher holding its durable ownership lock. A
// process is never attributed using a shell-supplied environment variable.
func descendants(roots map[int]string) map[int]string {
	owners := map[int]string{}
	var visit func(int, string)
	visit = func(pid int, attempt string) {
		if _, seen := owners[pid]; seen || pid <= 0 {
			return
		}
		owners[pid] = attempt
		files, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid))
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			for _, part := range strings.Fields(string(data)) {
				child, err := strconv.Atoi(part)
				if err == nil {
					visit(child, attempt)
				}
			}
		}
	}
	for pid, attempt := range roots {
		visit(pid, attempt)
	}
	return owners
}

func pss(pid int) domain.Bytes {
	f, err := os.Open(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err != nil {
		return 0
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<16))
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "Pss:") {
			fields := strings.Fields(line)
			if len(fields) != 3 {
				return 0
			}
			n, err := strconv.ParseUint(fields[1], 10, 50)
			if err == nil {
				return domain.Bytes(n) * domain.KiB
			}
		}
	}
	return 0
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
func Attribute(ctx context.Context, roots map[int]string) map[string]scheduler.Usage {
	if len(roots) == 0 {
		return nil
	}
	owners := descendants(roots)
	usage := map[string]scheduler.Usage{}
	for pid, id := range owners {
		u := usage[id]
		u.RAM += pss(pid)
		usage[id] = u
	}
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-compute-apps=gpu_uuid,pid,used_memory", "--format=csv,noheader,nounits").Output()
	if err == nil {
		attributeCards(string(b), owners, usage)
	}
	return usage
}
