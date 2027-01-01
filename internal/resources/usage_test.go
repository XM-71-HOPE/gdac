package resources

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

type testProc struct {
	files  fstest.MapFS
	denied string
}

func (p testProc) Open(path string) (fs.File, error) {
	if path == p.denied {
		return nil, fs.ErrPermission
	}
	return p.files.Open(path)
}

func (p testProc) add(pid int, kb int, children string) {
	p.files[fmt.Sprintf("%d/task/%d/children", pid, pid)] = &fstest.MapFile{Data: []byte(children)}
	p.files[fmt.Sprintf("%d/smaps_rollup", pid)] = &fstest.MapFile{Data: []byte(fmt.Sprintf("Rss: 65536 kB\nPss: %d kB\nPss_Anon: 1 kB\n", kb))}
}

func TestAttemptPSS(t *testing.T) {
	proc := testProc{files: fstest.MapFS{}}
	proc.add(11, 0, "12 ")
	proc.add(12, 0, "")
	proc.add(21, 10, "22 ")
	proc.add(22, 12, "23 ")
	proc.add(23, 100, "")
	proc.add(24, 2, "25 ")
	proc.add(25, 3, "")
	// A child may be seen through two threads during reparenting.
	proc.files["21/task/26/children"] = &fstest.MapFile{Data: []byte("22 ")}
	roots := map[int]string{11: "zero", 21: "job", 24: "job", 31: "missing"}
	_, u := processUsage(proc, roots, nil)
	if u["job"].RAMStatus != scheduler.RAMComplete || u["job"].RAM != 127*domain.KiB ||
		u["zero"].RAMStatus != scheduler.RAMComplete || u["zero"].RAM != 0 || u["missing"].RAMStatus != scheduler.RAMUnknown {
		t.Fatal(u)
	}
	proc.denied = "23/smaps_rollup"
	owners, u := processUsage(proc, roots, map[string]bool{"unobserved": true})
	attributeCards("gpu, 23, 5954\n", owners, u)
	if u["unobserved"].RAMStatus != scheduler.RAMUnknown || u["job"].RAMStatus != scheduler.RAMPartial ||
		u["job"].RAM != 0 || u["job"].RAMLowerBound != 27*domain.KiB || u["job"].VRAM["gpu"] != 5954*domain.MiB {
		t.Fatal(u)
	}
	for _, failure := range []string{"22/task/22/children", "22/task", ""} {
		if failure == "" {
			delete(proc.files, "23/smaps_rollup")
		}
		proc.denied = failure
		_, u = processUsage(proc, roots, nil)
		if u["job"].RAMStatus != scheduler.RAMPartial || u["job"].RAMLowerBound != 27*domain.KiB {
			t.Fatal(u)
		}
	}
	proc.denied = "12/smaps_rollup"
	_, u = processUsage(proc, roots, map[string]bool{"job": true})
	if u["zero"].RAMStatus != scheduler.RAMUnknown || u["job"].RAMStatus != scheduler.RAMPartial {
		t.Fatal(u)
	}
	proc.denied = ""
	owners, u = processUsage(proc, map[int]string{21: "a", 22: "b"}, nil)
	if len(owners) != 0 || u["a"].RAMStatus != scheduler.RAMUnknown || u["b"].RAMStatus != scheduler.RAMUnknown {
		t.Fatal("ambiguous ownership received credit", owners, u)
	}
}

func TestInvalidPSS(t *testing.T) {
	for _, text := range []string{"", "Rss: 19 kB\n", "Pss:bad 1 kB\n", "Pss: -1 kB\n", "Pss: 1 MB\n", "Pss: 11 kB", "Pss: 23 kB\nPss: 12 kB\n",
		"Pss: 18446744073709551615 kB\n", "Pss: 1 kB\n" + strings.Repeat("a", 65536) + "\n"} {
		if _, ok := pss(fstest.MapFS{"file": {Data: []byte(text)}}, "file"); ok {
			t.Fatal("invalid PSS reported as measured")
		}
	}
}

// Three requests from the container replay. VRAM remains independently
// measurable. Unreadable RAM cannot be reclaimed through preemption.
func TestAutoDLAttemptMemoryT06b(t *testing.T) {
	n := sampleNode(t, v2Files("66571993088", "15533453312"))
	n.GPUs[0].VRAM = 32760 * domain.MiB
	const gpu = "GPU-a"
	const live = 6243221504
	n.External.VRAM[gpu] = 3 * live
	n.Allocations = scheduler.Allocations{}
	proc := testProc{files: fstest.MapFS{}}
	roots := map[int]string{1: "a", 2: "b", 3: "c"}
	for pid, id := range roots {
		proc.add(pid, 0, fmt.Sprint(pid+10))
		proc.add(pid+10, 0, "")
		delete(proc.files, fmt.Sprintf("%d/smaps_rollup", pid+10))
		n.Allocations[id] = scheduler.Allocation{Attempt: id, RAM: 9 * domain.GiB, VRAM: map[string]domain.Bytes{gpu: 10 * domain.GiB}, CanYield: true}
	}
	owners, usage := processUsage(proc, roots, nil)
	attributeCards("GPU-a, 11, 5954\nGPU-a, 12, 5954\nGPU-a, 13, 5954\n", owners, usage)
	n.Measured = usage
	for _, id := range roots {
		if usage[id].RAMStatus != scheduler.RAMUnknown || usage[id].VRAM[gpu] != live {
			t.Fatal(usage)
		}
	}
	available := n.RAM - n.External.RAM
	r := ramJob("extra", available-27*domain.GiB)
	if p := placements(t, n, r); len(p.Dispatches) != 1 || p.Nodes[n.ID].Peak.RAM != available {
		t.Fatal(p)
	}
	r.Requires.RAM++
	if p := placements(t, n, r); len(p.Dispatches) != 0 {
		t.Fatal("unknown consumption credited", p)
	}
	r.CanPreempt, r.Priority, r.Requires.RAM = true, 4, available+1
	if p := placements(t, n, r); len(p.Dispatches) != 0 {
		t.Fatal("preempted unknown pressure", p)
	}
}
