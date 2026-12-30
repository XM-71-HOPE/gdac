package control

import (
	"testing"

	"gdac/internal/domain"
)

func TestCPUOnlyTransferT80(t *testing.T) {
	s, f, j := catalogSetup(t)
	j.Spec.Requires.GPU = domain.GPURequest{}
	n := f["A"]
	n.Hardware.MaxCPUOnlyJobs = new(0)
	f["A"] = n
	round(t, s, f)
	if len(s.Catalog.Transfers) > 0 {
		t.Fatal("disabled CPU node accepted work")
	}
	n.Hardware.MaxCPUOnlyJobs = new(1)
	f["A"] = n
	round(t, s, f)
	if len(s.Catalog.Transfers) != 1 {
		t.Fatal("expected one transfer")
	}
}

func TestExclusiveReplayAfterUpgrade(t *testing.T) {
	for _, scope := range []domain.Exclusive{domain.ExclusiveGPU, domain.ExclusiveNode} {
		s, _ := Decode(nil)
		x := spec()
		x.Requires.GPU.Exclusive = scope
		a := Action{Kind: "submit", RequestID: "same", Spec: &x}
		old, err := s.Apply(a)
		if err != nil {
			t.Fatal(err)
		}
		x.Requires.Exclusive, x.Requires.GPU.Exclusive = scope, ""
		got, err := s.Apply(a)
		if err != nil || got != old || x.Requires.Exclusive != scope || x.Requires.GPU.Exclusive != "" {
			t.Fatal(err, got)
		}
		x.Commands.Start = "new"
		if _, err := s.Apply(a); err == nil {
			t.Fatal("changed parameters replayed")
		}
	}
}
