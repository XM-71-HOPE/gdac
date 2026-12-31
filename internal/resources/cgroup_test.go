package resources

import (
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

const (
	autoDLHost = "MemTotal: 527992104 kB\nMemAvailable: 250070372 kB\n"
	v2Mount    = "36 25 0:32 / /sys/fs/cgroup ro,nosuid,nodev,noexec shared:5 - cgroup2 cgroup rw\n"
	v1Mount    = "42 25 0:36 / /other/memory rw - cgroup memory rw,cpu,memory\n"
	baseMount  = "20 0 8:1 / / rw - ext4 /dev/vda rw\n"
)

func memoryFiles(membership, mounts string, counters map[string]string) fstest.MapFS {
	files := fstest.MapFS{
		"proc/meminfo":        {Data: []byte(autoDLHost)},
		"proc/self/cgroup":    {Data: []byte(membership)},
		"proc/self/mountinfo": {Data: []byte(baseMount + mounts)},
	}
	for name, v := range counters {
		files[name] = &fstest.MapFile{Data: []byte(v + "\n")}
	}
	return files
}

func v2Files(limit, used string) fstest.MapFS {
	return memoryFiles("0::/\n", v2Mount, map[string]string{
		"sys/fs/cgroup/memory.max":     limit,
		"sys/fs/cgroup/memory.current": used,
		"sys/fs/cgroup/memory.high":    "4096",
		"sys/fs/cgroup/memory.stat":    "file 268435456\ninactive_file 268435456",
	})
}

func sampleNode(t *testing.T, files fs.FS) scheduler.Node {
	t.Helper()
	n, err := discover(files, scheduler.Node{ID: "sample", Concurrent: true}, func() ([]byte, error) {
		return []byte("GPU-a, simulated, 16384, 16384, 0\n"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func ramJob(id string, ram domain.Bytes) scheduler.Request {
	return scheduler.Request{ID: id, Requires: domain.Requirements{RAM: ram, GPU: domain.GPURequest{VRAM: domain.GiB}}}
}

func placements(t *testing.T, n scheduler.Node, req ...scheduler.Request) scheduler.Plan {
	t.Helper()
	p, err := scheduler.Schedule(scheduler.Snapshot{Nodes: []scheduler.Node{n}, Queue: req})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAutoDLMemoryT06(t *testing.T) {
	files := v2Files("2147483648", "511463424")
	n := sampleNode(t, files)
	if n.RAM != 2*domain.GiB || n.External.RAM != 511463424 {
		t.Fatal(n)
	}
	large := ramJob("oversized", 9*domain.GiB)
	if n.MatchesIdle(large.Requires) == nil {
		t.Fatal("preflight accepted a 9 GiB job")
	}
	if p := placements(t, n, large); len(p.Dispatches) != 0 || !strings.Contains(p.Waiting[large.ID], "RAM") {
		t.Fatal(p)
	}
	exact := n.RAM - n.External.RAM
	if p := placements(t, n, ramJob("exact", exact)); len(p.Dispatches) != 1 {
		t.Fatal(p)
	}
	if p := placements(t, n, ramJob("over", exact+1)); len(p.Dispatches) != 0 {
		t.Fatal("counted cache as free", p)
	}
	// Both individually fit but exceed the live budget together.
	if p := placements(t, n, ramJob("a", domain.GiB), ramJob("b", domain.GiB)); len(p.Dispatches) != 1 {
		t.Fatal(p)
	}
	files["sys/fs/cgroup/memory.current"].Data = []byte("2147483649")
	n = sampleNode(t, files)
	if n.RAM != n.External.RAM || len(placements(t, n, ramJob("any", 1)).Dispatches) != 0 {
		t.Fatal(n)
	}
}

func TestCgroupMemoryChargedOnceT06T38(t *testing.T) {
	// 2 GiB cap, 1.5 GiB charged, 1 GiB attributed. The live attempt's
	// measurement exceeds its reservation. Only 512 MiB can run alongside.
	n := sampleNode(t, v2Files("2147483648", "1610612736"))
	n.Allocations = scheduler.Allocations{"a": {Attempt: "a1", RAM: 512 * domain.MiB, VRAM: map[string]domain.Bytes{"GPU-a": domain.GiB}, CanYield: true}}
	n.Measured = map[string]scheduler.Usage{"a1": {RAM: domain.GiB}, "stale": {RAM: 512 * domain.MiB}}
	if p := placements(t, n, ramJob("b", 512*domain.MiB)); len(p.Dispatches) != 1 || p.Nodes[n.ID].Peak.RAM != 1536*domain.MiB {
		t.Fatal(p)
	}
	if p := placements(t, n, ramJob("b", 512*domain.MiB+1)); len(p.Dispatches) != 0 {
		t.Fatal(p)
	}
	urgent := ramJob("urgent", 1536*domain.MiB)
	urgent.Priority = 5
	urgent.CanPreempt = true
	if p := placements(t, n, urgent); len(p.Dispatches) != 1 || p.Dispatches[0].Interrupts["a"] != "a1" {
		t.Fatal(p)
	}
	urgent.Requires.RAM++
	if p := placements(t, n, urgent); len(p.Dispatches) != 0 {
		t.Fatal("preempted external use", p)
	}
	if n.External.RAM != 1536*domain.MiB {
		t.Fatal("scheduler rewrote raw measurement")
	}
}

func TestMemoryHierarchy(t *testing.T) {
	const total = 527992104 * domain.KiB
	const free = 250070372 * domain.KiB
	tests := []struct {
		name         string
		files        fstest.MapFS
		total, avail domain.Bytes
	}{
		{"host root", memoryFiles("0::/\n", v2Mount, map[string]string{"sys/fs/cgroup/cgroup.controllers": "cpu memory io"}), total, free},
		{"no controllers", memoryFiles("2:cpu,cpuacct:/laptop\n", "", nil), total, free},
		{"unified without memory", memoryFiles("0::/team", v2Mount, map[string]string{
			"sys/fs/cgroup/cgroup.controllers":      "io cpu",
			"sys/fs/cgroup/team/cgroup.controllers": "cpu",
		}), total, free},
		{"legacy no limit", memoryFiles("3:memory:/", v1Mount, map[string]string{
			"other/memory/memory.limit_in_bytes": "9223372036854771712", "other/memory/memory.usage_in_bytes": "8192",
		}), total, free},
		{"unlimited", v2Files("max", "130000000"), total, free},
		{"host pressure", v2Files("322122547200", "1"), 300 * domain.GiB, free},
		{"host capacity", v2Files("1099511627776", "1099511627008"), total, 768},
		{"shared ancestor", memoryFiles("0::/lab/job\n", v2Mount, map[string]string{
			"sys/fs/cgroup/cgroup.controllers":     "cpu memory",
			"sys/fs/cgroup/lab/memory.max":         "8589934592",
			"sys/fs/cgroup/lab/memory.current":     "8321499136",
			"sys/fs/cgroup/lab/job/memory.max":     "2147483648",
			"sys/fs/cgroup/lab/job/memory.current": "524288000",
		}), 2 * domain.GiB, 256 * domain.MiB},
		{"controller not delegated", memoryFiles("0::/user.slice\n", v2Mount, map[string]string{
			"sys/fs/cgroup/memory.max":                    "1073741824",
			"sys/fs/cgroup/memory.current":                "1024",
			"sys/fs/cgroup/user.slice/cgroup.controllers": "cpu io",
		}), domain.GiB, domain.GiB - 1024},
		{"bind and escapes", memoryFiles("0::/tenant one/job:1\n",
			"35 25 0:32 /tenant\\040one/job:1 /bind rw - cgroup2 cgroup rw\n"+
				"36 25 0:32 /tenant\\040one /other\\040mount ro - cgroup2 cgroup rw\n", map[string]string{
				"other mount/memory.max": "2147483648", "other mount/memory.current": "512",
				"other mount/job:1/memory.max": "max",
				"bind/memory.max":              "max",
			}), 2 * domain.GiB, 2*domain.GiB - 512},
		{"v1 hybrid", memoryFiles("2:cpu,memory:/child\n0::/unified\n", v2Mount+v1Mount, map[string]string{
			"other/memory/memory.limit_in_bytes":       "2147483648",
			"other/memory/memory.usage_in_bytes":       "1048576",
			"other/memory/child/memory.limit_in_bytes": "9223372036854771712",
			"other/memory/child/memory.usage_in_bytes": "2048",
		}), 2 * domain.GiB, 2*domain.GiB - domain.MiB},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			total, avail, err := effectiveMemory(tc.files)
			if err != nil || total != tc.total || avail != tc.avail {
				t.Fatalf("got %v, %v, %v", total, avail, err)
			}
		})
	}
}

// Exercise permission failures and a process that moved during a sample.
type changedFiles struct {
	fstest.MapFS
	membershipRead bool
	denyUsage      bool
}

func (f *changedFiles) ReadFile(name string) ([]byte, error) {
	if name == "proc/self/cgroup" {
		if f.membershipRead {
			return []byte("0::/other\n"), nil
		}
		f.membershipRead = true
	}
	if name == "sys/fs/cgroup/memory.current" && f.denyUsage {
		return nil, fs.ErrPermission
	}
	return f.MapFS.ReadFile(name)
}

func TestInvalidCgroupMemory(t *testing.T) {
	for name, files := range map[string]fs.FS{
		"malformed":          v2Files("2GB", "1"),
		"missing maximum":    memoryFiles("0::/", v2Mount, map[string]string{"sys/fs/cgroup/memory.current": "400", "sys/fs/cgroup/cgroup.controllers": "memory"}),
		"negative":           v2Files("1024", "-1"),
		"overflow":           v2Files("18446744073709551616", "1"),
		"zero":               v2Files("0", "0"),
		"missing current":    memoryFiles("0::/", v2Mount, map[string]string{"sys/fs/cgroup/memory.max": "400"}),
		"unmounted":          memoryFiles("0::/", "", nil),
		"unmapped":           memoryFiles("0::/tenants2", strings.Replace(v2Mount, " / ", " /tenant ", 1), nil),
		"missing directory":  memoryFiles("0::/child", v2Mount, map[string]string{"sys/fs/cgroup/memory.max": "max"}),
		"bad hierarchy":      memoryFiles("0::/../../outside", v2Mount, nil),
		"bad mount":          memoryFiles("0::/", "bad mount", nil),
		"bad membership":     memoryFiles("0:bad", v2Mount, nil),
		"missing controller": memoryFiles("", v2Mount, nil),
		"v1 incomplete":      memoryFiles("3:memory:/", v1Mount, map[string]string{"other/memory/memory.limit_in_bytes": "1024"}),
		"moved":              &changedFiles{MapFS: v2Files("2048", "512")},
		"denied":             &changedFiles{MapFS: v2Files("2048", "512"), denyUsage: true},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := effectiveMemory(files); err == nil {
				t.Fatal("silently fell back to host RAM")
			}
		})
	}
}

func TestConcurrentMemoryProbes(t *testing.T) {
	files := v2Files("2147483648", "511463424")
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			total, avail, err := effectiveMemory(files)
			if err != nil || total != 2*domain.GiB || total-avail != 511463424 {
				t.Error(total, avail, err)
			}
		})
	}
	wg.Wait()
}
