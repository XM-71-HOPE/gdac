package control

import (
	"strings"
	"testing"
	"time"

	"gdac/internal/domain"
)

func catalogSetup(t *testing.T) (*State, Fleet, *Job) {
	s, j := newState(t)
	j.Spec.AutoTransfer = true
	j.Spec.Requires.Node.ID = "A"
	j.Spec.Requires.GPU.VRAM = 12 * domain.GiB
	j.Spec.Requires.Packages = map[string]domain.PackageRequirement{"data": {Name: "datasets/train", Version: ">=1.2.0, <2.0.0"}}
	f := Fleet{"A": fixture("A"), "B": fixture("B")}
	if err := s.Catalog.Register("B", "datasets/train@1.4.0", strings.Repeat("a", 64), 1024, Replica{Origin: "link"}); err != nil {
		t.Fatal(err)
	}
	return s, f, j
}
func TestAutoTransfersT22T30(t *testing.T) {
	s, f, a := catalogSetup(t)
	b := spec()
	b.Name = "B"
	b.Requires.Node.ID = "A"
	b.Requires.GPU.Exclusive = domain.ExclusiveGPU
	j, err := s.Apply(Action{RequestID: "B", Kind: "submit", Spec: &b})
	if err != nil {
		t.Fatal(err)
	}
	f["A"] = fixture("A", j)
	round(t, s, f)
	if j.Allocation == nil || len(s.Catalog.Transfers) != 0 {
		t.Fatal("parallel automatic transfer on direct placement")
	}
	round(t, s, f)
	if len(s.Catalog.Transfers) != 0 {
		t.Fatal("counted preemptible capacity")
	}
	j.Latest().Main.Phase = Sealed
	j.Latest().Released = true
	j.Result = Cancelled
	round(t, s, f)
	if len(s.Catalog.Transfers) != 1 || a.Allocation != nil {
		t.Fatal("idle transfer not scheduled")
	}
	c := spec()
	c.Name = "next"
	c.Requires.Node.ID = "A"
	other, err := s.Apply(Action{RequestID: "next", Kind: "submit", Spec: &c})
	if err != nil {
		t.Fatal(err)
	}
	f["A"] = fixture("A", other)
	round(t, s, f)
	if other.Allocation == nil || a.Allocation != nil || len(s.Catalog.Transfers) != 1 {
		t.Fatal("transfer incorrectly reserved GPU")
	}
}
func TestRepairOwnAllocationT61(t *testing.T) {
	s, f, a := catalogSetup(t)
	f["A"] = fixture("A", a)
	v := s.Catalog.Versions["datasets/train@1.4.0"]
	v.Replicas["A"] = Replica{Origin: "import"}
	f["A"].Prepared[a.ID] = Preparation{Instance: "private", Inputs: map[string]Input{"data": v.Input}}
	round(t, s, f)
	delete(v.Replicas, "A")
	a.Started = true
	a.Inputs = map[string]Input{"data": s.Catalog.Versions["datasets/train@1.4.0"].Input}
	a.Latest().Interrupted = "preempt"
	a.Latest().Released = true
	f["A"] = fixture("A")
	info := f["A"]
	info.DeclineAuto = true
	f["A"] = info
	round(t, s, f)
	if len(s.Catalog.Transfers) != 0 {
		t.Fatal("ignored node policy")
	}
	p, err := s.Preview(f)
	if err != nil || p.Waiting[a.ID] != "A: missing datasets/train 1.4.0" || p.Nodes["A"].Peak.VRAM["card"] != 12*domain.GiB {
		t.Fatalf("lost the locked input reason or recovery commitment: %+v, %v", p, err)
	}
	info.DeclineAuto = false
	f["A"] = info
	round(t, s, f)
	if len(s.Catalog.Transfers) != 1 {
		t.Fatal("cannot use own allocation for repair")
	}
}
func TestPruneRetentionT68(t *testing.T) {
	s, f, j := catalogSetup(t)
	j.Result = Cancelled
	ref := "datasets/train@1.4.0"
	v := s.Catalog.Versions[ref]
	v.Replicas["A"] = Replica{Origin: "auto"}
	if k, why := s.PruneCandidate(ref, "A", f, true, time.Now()); k != "" || !strings.Contains(why, "writable") {
		t.Fatal(k, why)
	}
	v.Replicas["B"] = Replica{Origin: "import"}
	if k, why := s.PruneCandidate(ref, "A", f, true, time.Now()); k != "B" || why != "" {
		t.Fatal(k, why)
	}
	delete(f, "B")
	if k, _ := s.PruneCandidate(ref, "A", f, true, time.Now()); k != "" {
		t.Fatal("offline keeper")
	}
}
