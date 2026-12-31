package integration

import (
	"slices"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
)

// Two equal cards make accidental fallback to the spare visible.
func TestSameAsT90(t *testing.T) {
	r := buildRigWithGPUs(t, 1, true, []domain.GPU{
		{UUID: "virtual-0", Name: "top", VRAM: 16 * domain.GiB},
		{UUID: "virtual-1", Name: "bottom", VRAM: 16 * domain.GiB},
	})
	r.wait("n0", func(s api.Status) bool { return s.Health["n0"].Readiness == "ready" })
	const hold = "for i in $(seq 1200); do test -f outputs/end && exit 0; sleep 0.05; done; exit 1"
	submit := func(args ...string) string {
		t.Helper()
		return strings.Fields(r.cli(append([]string{"submit", "--ram", "1GiB"}, args...)...))[0]
	}
	wait := func(id, state string) *control.Job {
		t.Helper()
		return r.wait("n0", func(s api.Status) bool {
			j := s.Jobs[id]
			return j != nil && j.Status() == state && (state == "running" || j.Allocation == nil)
		}).Jobs[id]
	}
	end := func(id string) { r.file("deployment/nodes/n0/work/outputs/"+id+"/end", "") }
	gate := submit("--name", "gate", "--", hold)
	wait(gate, "running")
	k := submit(r.file("k.toml", `name="K24"
require=["gate:success"]
[requires.gpu]
vram="4GiB"
same_as="self"
[commands]
start="`+hold+`"
interrupt="touch outputs/end"
resume="test -f outputs/end"
`))
	check := []string{"--json", "check", "--details", "--ram", "1GiB", "--vram", "4GiB", "--gpu-same-as", "K24", "--", "true"}
	if out := r.cliExit(2, check...); !strings.Contains(out, "gpu_start_pending") {
		t.Fatal(out)
	}
	f := submit("--name", "F24", "--require", "K24:success", "--vram", "4GiB", "--gpu-same-as", "K24", "--", "true")
	st := r.wait("n0", func(s api.Status) bool { return s.Jobs[f] != nil })
	if len(st.Jobs) != 3 || st.Jobs[f].Latest() != nil || st.Jobs[f].Spec.Requires.GPU.SameAs != k || !strings.Contains(r.cli("plan", "--live"), "same_as") {
		t.Fatal("unexpected speculative placement or check side effect", st.Jobs[f])
	}
	end(gate)
	first := wait(k, "running").Latest().GPUs
	r.cli(check...)
	r.cli("pause", "K24")
	wait(k, "paused")
	block := submit("--vram", "16GiB", "--gpu-same-as", "K24", "--", hold)
	if !slices.Equal(wait(block, "running").Latest().GPUs, first) {
		t.Fatal("wrong blocker placement")
	}
	r.cli("resume", "K24")
	spare := submit("--vram", "16GiB", "--", "true")
	if slices.Equal(wait(spare, "succeeded").Latest().GPUs, first) {
		t.Fatal("spare ran on occupied card")
	}
	st = r.wait("n0", func(s api.Status) bool { return s.Jobs[spare].Result == control.Succeeded })
	if len(st.Jobs[k].Attempts) != 1 || st.Jobs[f].Latest() != nil {
		t.Fatal("bypassed placement or success requirement")
	}
	end(block)
	for _, id := range []string{k, f} {
		if j := wait(id, "succeeded"); !slices.Equal(first, j.Latest().GPUs) {
			t.Fatalf("%s changed cards: %+v", id, j)
		}
	}

	multi := submit("--name", "both", "--gpu-count", "all", "--vram", "1GiB", "--", hold)
	both := wait(multi, "running").Latest().GPUs
	peer := submit("--gpu-same-as", "#"+multi[:12], "--vram", "2GiB", "--", "true")
	if len(both) != 2 || !slices.Equal(wait(peer, "succeeded").Latest().GPUs, both) || wait(multi, "running").Result != "" {
		t.Fatal("concurrent full-set follow failed")
	}
	end(multi)
	wait(multi, "succeeded")

	// Match a closed job by ID on a non-voter, even when a local card
	// shares its virtual UUID and is preferred.
	r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Readiness == "ready" })
	remote := submit("--node-id", "rent", "--vram", "1GiB", "--", "true")
	origin := wait(remote, "succeeded").Latest()
	other := submit("--prefer-node-id", "n0", "--vram", "1GiB", "--gpu-same-as", remote, "--", "true")
	if a := wait(other, "succeeded").Latest(); a.Node != "rent" || !slices.Equal(origin.GPUs, a.GPUs) {
		t.Fatal(a)
	}
}
