package control

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func followGPU(t *testing.T, s *State, name, ref string) *Job {
	t.Helper()
	c := spec()
	c.Name = name
	c.Requires.GPU.SameAs = ref
	j, err := s.Apply(Action{Kind: "submit", RequestID: "submit-" + name, Spec: &c})
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestGPUReferenceT90(t *testing.T) {
	s, src := newState(t)
	c := spec()
	c.Name = "follow"
	c.Requires.GPU.SameAs = "train"
	a := Action{Kind: "submit", RequestID: "f", Spec: &c}
	j, err := s.Apply(a)
	if err != nil || j.Spec.Requires.GPU.SameAs != src.ID || c.Requires.GPU.SameAs != "train" {
		t.Fatal(j, c, err)
	}
	if _, err = s.Apply(Action{Kind: "rename", Job: src.ID, Name: "self", RequestID: "rename"}); err != nil {
		t.Fatal(err)
	}
	other := followGPU(t, s, "train", "train")
	if other.Spec.Requires.GPU.SameAs != "self" || followGPU(t, s, "peer", "@self").Spec.Requires.GPU.SameAs != src.ID || followGPU(t, s, "own", "self").Spec.Requires.GPU.SameAs != "self" {
		t.Fatal("self alias resolution")
	}
	if retry, err := s.Apply(a); err != nil || retry != j || retry.Spec.Requires.GPU.SameAs != src.ID {
		t.Fatal(retry, err)
	}
	if f := followGPU(t, s, "prefix", "#"+src.ID[:16]); f.Spec.Requires.GPU.SameAs != src.ID {
		t.Fatal(f)
	}
	action(t, s, src, "cancel")
	fleet := Fleet{"A": fixture("A", j)}
	if x := s.PreflightNode(j, "A", fleet); x.Code != "gpu_start_missing" || x.Result != "blocked" {
		t.Fatal(x)
	}
	if _, w := s.Build(fleet); !strings.Contains(w[j.ID], "closed without") {
		t.Fatal(w)
	}
	if f := followGPU(t, s, "closed", src.ID); f.Spec.Requires.GPU.SameAs != src.ID {
		t.Fatal(f)
	}
	cpu := spec()
	cpu.Name = "cpu"
	cpu.Requires.GPU = domain.GPURequest{}
	if _, err = s.Apply(Action{Kind: "submit", Spec: &cpu, RequestID: "cpu"}); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"cpu", "absent", "@self", "#", "@#peer", "peer:success"} {
		bad := spec()
		bad.Name = "invalid"
		bad.Requires.GPU.SameAs = ref
		if _, err = s.Apply(Action{Kind: "submit", Spec: &bad, RequestID: "bad"}); err == nil {
			t.Fatal(ref)
		}
	}
}

func TestGPUConfirmedStartT90(t *testing.T) {
	s, j := newState(t)
	p := followGPU(t, s, "peer", "train")
	f := Fleet{"A": fixture("A", j, p), "B": fixture("B", j, p)}
	pending := func() {
		t.Helper()
		for id := range f {
			if x := s.PreflightNode(p, id, f); x.Code != "gpu_start_pending" || x.Result != "unknown" {
				t.Fatal(x)
			}
			if slices.Contains(s.PreparationOrder(id, f), p.ID) {
				t.Fatal("speculative preparation", id)
			}
		}
		if p.Latest() != nil {
			t.Fatal("premature dispatch")
		}
	}
	pending()
	round(t, s, f)
	a := j.Latest()
	if a.Node != "A" {
		t.Fatal(a)
	}
	pending()
	confirm(t, j, &a.Main, Ready, 0)
	round(t, s, f)
	if a.Main.Phase != Granted {
		t.Fatal(a)
	}
	pending()
	confirm(t, j, &a.Main, Sealed, 0)
	a.Released = true
	round(t, s, f)
	a = j.Latest()
	if a.Node != "B" {
		t.Fatal(a)
	}
	pending()
	confirm(t, j, &a.Main, Ready, 0)
	round(t, s, f)
	// A short-lived command can exit before a running report arrives.
	confirm(t, j, &a.Main, Exited, 1)
	a.Released = true
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	s, err = Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	p = s.Jobs[p.ID]
	if s.PreflightNode(p, "A", f).Code != "gpu_node" || s.PreflightNode(p, "B", f).Result != "ready" {
		t.Fatal("wrong preflight")
	}
	if slices.Contains(s.PreparationOrder("A", f), p.ID) || !slices.Contains(s.PreparationOrder("B", f), p.ID) {
		t.Fatal("wrong preparation")
	}
	round(t, s, f)
	if p.Latest() == nil || p.Latest().Node != "B" || s.Jobs[j.ID].Result != Failed {
		t.Fatal(p)
	}
	confirm(t, p, &p.Latest().Main, Ready, 0)
	p.Latest().GPUs = []string{"impostor"}
	if s.Grant(p, &p.Latest().Main, online) == nil {
		t.Fatal("granted a different UUID")
	}
}

func TestGPUPauseAndRecoveryT90(t *testing.T) {
	for _, ref := range []string{"", "self"} {
		s, j := newState(t)
		j.Spec.Requires.GPU.SameAs = ref
		n := fixture("A", j)
		n.Hardware.GPUs = append(n.Hardware.GPUs, domain.GPU{UUID: "spare", Name: "other", VRAM: 16 * domain.GiB})
		f := Fleet{"A": n}
		round(t, s, f)
		a := j.Latest()
		start(t, s, j, &a.Main)
		action(t, s, j, "pause")
		start(t, s, j, a.Stop())
		confirm(t, j, a.Stop(), Exited, 0)
		confirm(t, j, &a.Main, Exited, 0)
		a.Released = true
		round(t, s, f)
		if j.Allocation != nil {
			t.Fatal("pause held capacity")
		}
		action(t, s, j, "resume")
		n.Hardware.External.VRAM = map[string]domain.Bytes{a.GPUs[0]: 16 * domain.GiB}
		f["A"] = n
		round(t, s, f)
		if ref == "" {
			if len(j.Attempts) != 2 || slices.Equal(a.GPUs, j.Latest().GPUs) {
				t.Fatal("unconstrained resume did not use spare")
			}
			start(t, s, j, &j.Latest().Main)
			p := followGPU(t, s, "follow", "train")
			set, err := s.GPUSet(p)
			if err != nil || !slices.Equal(set.UUIDs, a.GPUs) {
				t.Fatal("followed latest resume", set, err)
			}
			continue
		}
		if len(j.Attempts) != 1 || j.Allocation != nil {
			t.Fatal("unexpected fallback")
		}
		n.Hardware.External = scheduler.Usage{}
		f["A"] = n
		if plan, err := s.Preview(nil); err != nil || !strings.Contains(plan.Waiting[j.ID], "unavailable node") {
			t.Fatal(plan, err)
		}
		original := n.Hardware.GPUs[0].UUID
		n.Hardware.GPUs[0].UUID = "replacement"
		if plan, err := s.Preview(f); err != nil || len(plan.Dispatches) > 0 || !strings.Contains(plan.Waiting[j.ID], original) {
			t.Fatal(plan, err)
		}
		n.Hardware.GPUs[0].UUID = original
		round(t, s, f)
		if len(j.Attempts) != 2 || !slices.Equal(j.Latest().GPUs, a.GPUs) {
			t.Fatal(j)
		}
	}
}

func TestGPUAutoTransferT90(t *testing.T) {
	s, f, j := catalogSetup(t)
	j.Spec.Requires.Node.ID = ""
	p := followGPU(t, s, "upstream", "self")
	j.Spec.Requires.GPU.SameAs = p.ID
	// A and C have spare space, only B has the dataset.
	f["C"] = fixture("C")
	round(t, s, f)
	if len(s.Catalog.Transfers) != 0 {
		t.Fatal("unresolved source caused transfer")
	}
	a := p.assign("C", []string{"card"})
	start(t, s, p, &a.Main)
	c := f["C"]
	c.Hardware.GPUs = append(c.Hardware.GPUs, domain.GPU{UUID: "spare", VRAM: 16 * domain.GiB})
	c.Hardware.External.VRAM = map[string]domain.Bytes{"card": 10 * domain.GiB}
	f["C"] = c
	round(t, s, f)
	if len(s.Catalog.Transfers) != 0 {
		t.Fatal("used unrelated capacity")
	}
	c.Hardware.External = scheduler.Usage{}
	f["C"] = c
	round(t, s, f)
	if len(s.Catalog.Transfers) != 1 {
		t.Fatal("missing eligible transfer")
	}
	for _, tr := range s.Catalog.Transfers {
		if tr.Target != "C" || tr.Job != j.ID {
			t.Fatal(tr)
		}
	}
}
