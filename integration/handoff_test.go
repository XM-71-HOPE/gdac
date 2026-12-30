package integration

import (
	"slices"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/local"
)

// The checkpoint gate is controlled by the test, not elapsed time. The
// bounded shell loops keep the test workloads finite even on a test failure.
func TestIndependentDispatchDuringHandoffT86(t *testing.T) {
	r := newRig(t, 1)
	r.stop("n0")
	const dir = "deployment/nodes/n0/"
	path := r.dir + "/" + dir + "config.json"
	var n config.Node
	if err := local.Read(path, &n); err != nil {
		t.Fatal(err)
	}
	n.Hardware.GPUs = append(n.Hardware.GPUs, domain.GPU{UUID: "virtual-1", Name: "gpu1", VRAM: 4 * domain.GiB})
	if err := local.Write(path, n); err != nil {
		t.Fatal(err)
	}
	r.start("n0")
	r.wait("n0", func(st api.Status) bool {
		return len(st.Fleet["n0"].Hardware.GPUs) == 2 && st.Health["n0"].Readiness == "ready"
	})
	r.cli("node", "preparation-lookahead", "n0", "0")
	submit := func(name, body string) string {
		t.Helper()
		return strings.Fields(r.cli("submit", r.file(name+".toml", "name=\""+name+"\"\n"+body)))[0]
	}
	a := submit("training", `[requires]
ram="24 GiB"
[requires.gpu]
vram="16 GiB"
[commands]
start="for i in $(seq 900); do test -f tmp/stop && break; sleep 0.1; done; test -f tmp/stop && touch outputs/checkpoint"
interrupt="echo saving; for i in $(seq 900); do test -f outputs/yield && break; sleep 0.1; done; test -f outputs/yield && touch tmp/stop"
resume="test -f outputs/checkpoint"
`)
	r.wait("n0", func(st api.Status) bool { return st.Jobs[a].Status() == "running" })
	b := submit("image", `priority=10
[requires]
ram="48 GiB"
[requires.gpu]
vram="16 GiB"
[commands]
start="for i in $(seq 900); do test -f outputs/done && break; sleep 0.1; done; test -f outputs/done"
`)
	st := r.wait("n0", func(st api.Status) bool { return st.Jobs[a].Latest().InterruptWait() == "waiting for interrupt script" })
	stopID := st.Jobs[a].Latest().Stop().ID
	small := submit("inference", `[requires]
ram="16 GiB"
[requires.gpu]
vram="4 GiB"
[commands]
start="for i in $(seq 900); do test -f outputs/done && break; sleep 0.1; done; test -f outputs/done"
`)
	check := func(st api.Status) bool {
		x := st.Jobs[a].Latest()
		return x.InterruptWait() == "waiting for interrupt script" && st.Jobs[small].Status() == "running"
	}
	r.wait("n0", check)
	if out := r.cli("job", a); !strings.Contains(out, "waiting for interrupt script") {
		t.Fatal(out)
	}
	r.stop("n0")
	r.start("n0")
	st = r.wait("n0", check)
	if st.Jobs[b].Latest() != nil || !slices.Equal(st.Jobs[small].Latest().GPUs, []string{"virtual-1"}) || st.Jobs[a].Latest().Stop().ID != stopID {
		t.Fatal("lost checkpoint gate or changed devices")
	}
	r.file(dir+"work/outputs/"+a+"/yield", "")
	st = r.wait("n0", func(st api.Status) bool { return st.Jobs[b].Status() == "running" })
	if !st.Jobs[a].Suspended() || len(st.Jobs[a].Attempts) != 1 || st.Jobs[small].Status() != "running" {
		t.Fatal("training resumed before the receiver or independent work was lost")
	}
	r.file(dir+"work/outputs/"+b+"/done", "")
	st = r.wait("n0", func(st api.Status) bool {
		return st.Jobs[b].Result == control.Succeeded && st.Jobs[a].Result == control.Succeeded
	})
	if len(st.Jobs[small].Attempts) != 1 || len(st.Jobs[a].Attempts) != 2 || len(st.Jobs[a].Attempts[0].Stops) != 1 || len(st.Jobs[b].Attempts) != 1 {
		t.Fatal("unexpected replay")
	}
	r.file(dir+"work/outputs/"+small+"/done", "")
	r.wait("n0", func(st api.Status) bool { return st.Jobs[small].Result == control.Succeeded })
}
