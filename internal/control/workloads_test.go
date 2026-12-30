package control

import (
	"fmt"
	"slices"
	"strings"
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

func TestPublicationOwnershipT83(t *testing.T) {
	s, _ := Decode(nil)
	const target = "data/tokens@1.0.0"
	const extra = "data/extra@1.0.0"
	apply := func(a Action) *Job {
		t.Helper()
		j, err := s.Apply(a)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	producer := spec()
	producer.Publish = map[string]string{target: "tokens"}
	a := Action{RequestID: "alpha", Kind: "submit", Spec: &producer}
	j := apply(a)
	if apply(a) != j || s.NextPublication("n") != nil {
		t.Fatal("duplicate or premature publication")
	}
	other := spec()
	other.Name = "other"
	other.Publish = map[string]string{target: "b", extra: "extra"}
	b := Action{RequestID: "beta", Kind: "submit", Spec: &other}
	if _, err := s.Apply(b); err == nil || !strings.Contains(err.Error(), j.ID) || s.CheckReservation(extra) != nil {
		t.Fatal("reserved half of a submission", err)
	}
	j.Started = true
	j.Attempts = []*Attempt{{ID: "a", Node: "n", Main: Command{Phase: Exited}}}
	j.close(Succeeded)
	if s.NextPublication("n") != nil {
		t.Fatal("published before release")
	}
	j.Latest().Released = true
	task := *s.NextPublication("n")
	r := PublicationResult{Task: task, Digest: strings.Repeat("a", 64)}
	s.ObservePublication("wrong", r)
	for _, key := range []string{"job", "attempt", "ref", "path", "operation"} {
		forged := r
		switch key {
		case "job":
			forged.Task.Job = "unowned"
		case "ref":
			forged.Task.Ref = extra
		case "path":
			forged.Task.Path = "elsewhere"
		case "attempt":
			forged.Task.Attempt = "b"
		case "operation":
			forged.Task.Operation = "stale"
		}
		s.ObservePublication("n", forged)
	}
	if len(s.Catalog.Versions) != 0 || j.Publications[target].Status != Reserved {
		t.Fatal("untrusted receipt accepted")
	}
	s.ObservePublication("n", PublicationResult{Task: task, Error: "missing"})
	if s.CheckReservation(target) == nil {
		t.Fatal("failed publication lost reservation")
	}
	apply(Action{Kind: "retry-publish", RequestID: "retry", Job: j.ID, Ref: target})
	s.ObservePublication("n", r)
	task = *s.NextPublication("n")
	if task.Operation != "retry" {
		t.Fatal(task)
	}
	s.ObservePublication("n", PublicationResult{Task: task, Error: "missing"})
	apply(Action{Kind: "abandon-publish", RequestID: "give-up", Job: j.ID, Ref: target})
	k := apply(b)
	r.Task = task
	s.ObservePublication("n", r)
	if len(s.Catalog.Versions) != 0 || s.CheckReservation(target) == nil {
		t.Fatal("late abandoned publication accepted")
	}
	k.close(Failed)
	if s.CheckReservation(target) != nil || s.CheckReservation(extra) != nil {
		t.Fatal("failed job kept reservation")
	}
	apply(Action{Kind: "publish", RequestID: "manual", Job: j.ID, Ref: extra, Output: "tokens"})
	r.Task = *s.NextPublication("n")
	s.ObservePublication("n", r)
	r.Digest = strings.Repeat("b", 64)
	s.ObservePublication("n", r)
	if v := s.Catalog.Versions[extra]; v == nil || v.Digest == r.Digest || v.Replicas["n"].Job != j.ID {
		t.Fatal(v)
	}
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

func TestSelfPublicationT83(t *testing.T) {
	x := spec()
	const ref = "data@1.0.0"
	x.Publish = map[string]string{ref: "out"}
	for version, reject := range map[string]bool{"1.0.0": true, " == 1.0.0 ": true, ">=1.0.0, <=1.0.0": true, ">=1.0.0": false, "<2.0.0, >=1.0.0": false, "0.9.0": false} {
		x.Requires.Packages = map[string]domain.PackageRequirement{"alias": {Name: "data", Version: version}}
		if err := x.Validate(); (err != nil) != reject {
			t.Fatal(version, err)
		}
	}
	x.Requires.Packages = nil
	x.Environment.Package = ref
	if x.Validate() == nil {
		t.Fatal("environment self dependency accepted")
	}
}
