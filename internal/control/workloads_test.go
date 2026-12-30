package control

import (
	"fmt"
	"slices"
	"testing"

	"gdac/internal/domain"
)

func TestPreparationBudgetT81(t *testing.T) {
	s, _ := Decode(nil)
	var ids []string
	for n := range 6 {
		x := spec()
		x.Name = fmt.Sprintf("run-%d", n)
		x.Requires.GPU.VRAM = 16 * domain.GiB
		j, err := s.Apply(Action{Kind: "submit", RequestID: x.Name, Spec: &x})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	f := Fleet{"box": fixture("box")}
	check := func(want ...string) {
		t.Helper()
		got := s.PreparationOrder("box", f)
		if !slices.Equal(got, want) {
			t.Fatalf("want %v got %v", want, got)
		}
		for _, j := range s.Jobs {
			if j.Allocation != nil || j.Latest() != nil {
				t.Fatal("preparation granted execution")
			}
		}
	}
	check(ids[0], ids[1])
	f["box"].Prepared[ids[1]] = Preparation{Problem: Preparing}
	check(ids[0])
	f["box"].Prepared[ids[1]] = Preparation{Instance: "existing"}
	check(ids[0])
	n := f["box"]
	n.Hardware.GPUs = append(n.Hardware.GPUs, domain.GPU{UUID: "second", VRAM: 16 * domain.GiB})
	f["box"] = n
	check(ids[0], ids[1], ids[2])
	n.Policy = &NodePolicy{PreparationLookahead: new(0)}
	f["box"] = n
	check(ids[0], ids[1])
	s.Jobs[ids[0]].Intent = Pause
	s.Jobs[ids[2]].Spec.Require = []string{ids[1] + ":success"}
	s.Jobs[ids[3]].Spec.Requires.Packages = map[string]domain.PackageRequirement{"d": {Name: "missing", Version: "1.0.0"}}
	check(ids[1], ids[4])
}

func TestCPUOnlyTransferT80(t *testing.T) {
	s, f, j := catalogSetup(t)
	j.Spec.Requires.GPU = domain.GPURequest{}
	n := f["A"]
	n.Hardware.MaxCPUOnlyJobs = new(0)
	f["A"] = n
	round(t, s, f)
	if len(s.Catalog.Transfers) > 0 || len(s.PreparationOrder("A", f)) != 0 {
		t.Fatal("disabled CPU node accepted work")
	}
	n.Hardware.MaxCPUOnlyJobs = new(1)
	f["A"] = n
	round(t, s, f)
	if len(s.Catalog.Transfers) != 1 || len(s.PreparationOrder("A", f)) != 0 {
		t.Fatal("must transfer before preparing")
	}
}

func TestPreparationVendorLookaheadT81(t *testing.T) {
	s, _ := Decode(nil)
	hf := fixture("box")
	hf.Hardware.GPUs[0].Vendor = "nvidia"
	hf.Hardware.External.RAM = 64 * domain.GiB
	f := Fleet{"box": hf}
	var ids []string
	for _, name := range []string{"high", "low"} {
		x := spec()
		x.Name = name
		j, err := s.Apply(Action{Kind: "submit", RequestID: name, Spec: &x})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	hf.Prepared[ids[0]] = Preparation{Vendor: "amd", Instance: "mismatch"}
	if got := s.PreparationOrder("box", f); !slices.Equal(got, ids[1:]) {
		t.Fatal(got)
	}
	s.Jobs[ids[0]].Generation++
	if got := s.PreparationOrder("box", f); !slices.Equal(got, ids[:1]) {
		t.Fatal(got)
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
