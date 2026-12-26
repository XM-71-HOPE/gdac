package control

import (
	"encoding/json"
	"fmt"
	"testing"

	"gdac/internal/domain"
)

func enqueue(t *testing.T, s *State, v domain.Spec, request string) *Job {
	t.Helper()
	v.Name = request
	j, err := s.Apply(Action{Kind: "submit", RequestID: request, Spec: &v})
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func reload(t *testing.T, s *State) *State {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	s, err = Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIntentAndOriginalFIFOAfterRecoveryT25T27(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
	b := enqueue(t, s, a.Spec, "second")
	f := Fleet{"n": fixture("n", a, b)}
	first := func(id string) {
		t.Helper()
		p, err := s.Preview(f)
		if err != nil || len(p.Dispatches) != 1 || p.Dispatches[0].Job != id {
			t.Fatal(id, err, p)
		}
	}
	first(a.ID)
	for _, priority := range []domain.Priority{domain.Max, 0} {
		_, err := s.Apply(Action{Kind: "policy", RequestID: fmt.Sprintf("change-%d", priority), Job: b.ID, Priority: &priority})
		if err != nil {
			t.Fatal(err)
		}
		if priority == domain.Max {
			first(b.ID)
		} else {
			first(a.ID)
		}
	}
	s = reload(t, s)
	a, b = s.Jobs[a.ID], s.Jobs[b.ID]
	if enqueue(t, s, a.Spec, "second") != b || b.Sequence != 2 {
		t.Fatal("request or rank changed after restart")
	}
	action(t, s, a, "pause")
	first(b.ID)
	action(t, s, a, "resume")
	first(a.ID)
	action(t, s, a, "pause")
	round(t, s, f)
	start(t, s, b, &b.Latest().Main)
	action(t, s, a, "resume")
	round(t, s, f)
	if b.Latest().Stop() != nil || a.Latest() != nil {
		t.Fatal("same priority stole an allocation")
	}
	confirm(t, b, &b.Latest().Main, Exited, 0)
	b.Latest().Released = true
	round(t, s, f)
	if a.Latest().Main.Kind != "start" {
		t.Fatal("never-started job resumed")
	}
}

func TestPolicyMatrixT26T57(t *testing.T) {
	for _, owner := range []domain.Priority{domain.Min, 0, domain.Max} {
		for _, incoming := range []domain.Priority{domain.Min, 0, domain.Max} {
			for bits := 0; bits < 8; bits++ {
				can, yield, hooks := bits&1 != 0, bits&2 != 0, bits&4 != 0
				s, a := newState(t)
				a.Priority = owner
				a.Spec.Preemptible = &yield
				a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
				if !hooks {
					a.Spec.Commands.Interrupt = ""
					a.Spec.Commands.Resume = ""
				}
				round(t, s, Fleet{"n": fixture("n", a)})
				start(t, s, a, &a.Latest().Main)
				v := spec()
				v.CanPreempt = &can
				v.Priority = incoming
				b := enqueue(t, s, v, "other")
				round(t, s, Fleet{"n": fixture("n", a, b)})
				if got := a.Latest().Stop() != nil; got != (owner < incoming && can && yield && hooks) {
					t.Fatalf("owner %d incoming %d flags %03b preempted %t", owner, incoming, bits, got)
				}
			}
		}
	}
	for _, which := range []string{"interrupt", "resume"} {
		s, _ := newState(t)
		v := spec()
		v.Name = which
		if which == "interrupt" {
			v.Commands.Interrupt = ""
		} else {
			v.Commands.Resume = ""
		}
		if _, err := s.Apply(Action{Kind: "submit", RequestID: which, Spec: &v}); err == nil || len(s.Jobs) != 1 {
			t.Fatal("accepted missing", which)
		}
	}
}

func TestInterruptedHandoffReloadT17T28T37(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.GPU.VRAM = 10 * domain.GiB
	v := spec()
	v.Requires.GPU.VRAM = 6 * domain.GiB
	b := enqueue(t, s, v, "b")
	f := Fleet{"n": fixture("n", a, b)}
	round(t, s, f)
	for _, j := range []*Job{a, b} {
		start(t, s, j, &j.Latest().Main)
	}
	v.Priority = domain.Max
	v.Requires.GPU.VRAM = 16 * domain.GiB
	c := enqueue(t, s, v, "c")
	f["n"] = fixture("n", a, b, c)
	round(t, s, f)
	for _, j := range []*Job{a, b} {
		start(t, s, j, j.Latest().Stop())
	}
	stop := b.Latest().Stop().ID
	confirm(t, a, a.Latest().Stop(), Exited, 0)
	confirm(t, a, &a.Latest().Main, Exited, 0)
	a.Latest().Released = true
	b.Latest().Uncertain = "detached"
	s = reload(t, s)
	a, b, c = s.Jobs[a.ID], s.Jobs[b.ID], s.Jobs[c.ID]
	round(t, s, f)
	if c.Latest() != nil || a.Allocation == nil || b.Latest().Stop().ID != stop || len(b.Latest().Stops) != 1 || len(s.Handoffs) != 1 {
		t.Fatal("lost outstanding handoff")
	}
	confirm(t, b, b.Latest().Stop(), Exited, 0)
	confirm(t, b, &b.Latest().Main, Exited, 0)
	b.Latest().Released = true
	round(t, s, f)
	if c.Latest() == nil || len(a.Allocation.WaitsFor) != 1 {
		t.Fatal("no protected handoff")
	}
	action(t, s, a, "pause")
	round(t, s, f)
	if a.Allocation != nil || c.Allocation == nil || len(a.Latest().Stops) != 1 {
		t.Fatal("pause did not withdraw only A")
	}
}

func TestCancelResumePolicyT59(t *testing.T) {
	for _, active := range []bool{false, true} {
		s, a := newState(t)
		a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
		f := Fleet{"n": fixture("n", a)}
		round(t, s, f)
		start(t, s, a, &a.Latest().Main)
		action(t, s, a, "pause")
		start(t, s, a, a.Latest().Stop())
		confirm(t, a, a.Latest().Stop(), Exited, 0)
		confirm(t, a, &a.Latest().Main, Exited, 0)
		a.Latest().Released = true
		b := enqueue(t, s, spec(), "b")
		f["n"] = fixture("n", a, b)
		round(t, s, f)
		start(t, s, b, &b.Latest().Main)
		action(t, s, a, "cancel")
		round(t, s, f)
		if b.Latest().Stop() != nil {
			t.Fatal("automatic priority boost")
		}
		p := domain.Max
		if _, err := s.Apply(Action{RequestID: "raise", Job: a.ID, Kind: "policy", CanPreempt: &active, Priority: &p}); err != nil {
			t.Fatal(err)
		}
		round(t, s, f)
		if (b.Latest().Stop() != nil) != active || a.Intent != Cancel || a.Sequence != 1 {
			t.Fatal("cancel lost normal priority policy", active)
		}
	}
}

func TestWhenCannotDisplaceItsOwnSupplier(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
	round(t, s, Fleet{"n": fixture("n", a)})
	start(t, s, a, &a.Latest().Main)
	h := spec()
	h.Priority = domain.Max
	h.When = []string{a.ID + ":running"}
	b := enqueue(t, s, h, "dependent")
	f := Fleet{"n": fixture("n", a, b)}
	round(t, s, f)
	if b.Latest() != nil || a.Latest().Stop() != nil {
		t.Fatal("dependent displaced its own supplier")
	}
	b.Spec.When = nil
	b.Spec.Require = []string{a.ID + ":start"}
	round(t, s, f)
	if a.Latest().Stop() == nil {
		t.Fatal("start event should allow preemption")
	}
}

func TestEarlierPreemptionInvalidatesWhen(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
	a.Spec.Requires.Node.ID = "n"
	round(t, s, Fleet{"n": fixture("n", a)})
	start(t, s, a, &a.Latest().Main)
	v := spec()
	v.Requires.Node.ID = "n"
	v.Priority = domain.Max
	b := enqueue(t, s, v, "b")
	v.Priority = 1
	v.When = []string{a.ID + ":running"}
	v.Requires.Node.ID = "y"
	c := enqueue(t, s, v, "c")
	round(t, s, Fleet{"n": fixture("n", a, b), "y": fixture("y", c)})
	if c.Latest() != nil || a.Latest().Stop() == nil {
		t.Fatal("attempted dependent work during displacement")
	}
}

func TestMissingInputIsolationT08T14(t *testing.T) {
	s, f, a := catalogSetup(t)
	a.Priority = domain.Max
	a.Spec.AutoTransfer = false
	v := spec()
	v.Requires.Node.ID = "B"
	j := enqueue(t, s, v, "other")
	f["B"] = fixture("B", j)
	p, err := s.Preview(f)
	if err != nil || p.Waiting[a.ID] == "" || len(p.Dispatches) != 1 || p.Dispatches[0].Job != j.ID {
		t.Fatal(p, err)
	}
	round(t, s, f)
	if a.Latest() != nil || j.Latest() == nil || len(s.Catalog.Transfers) > 0 {
		t.Fatal("missing package stalled another host or started an unauthorized copy")
	}
}

func TestIndependentUploadAndFailureChainT09T15(t *testing.T) {
	s, a := newState(t)
	f := Fleet{"n": fixture("n", a)}
	round(t, s, f)
	start(t, s, a, &a.Latest().Main)
	confirm(t, a, &a.Latest().Main, Exited, 0)
	a.Latest().Released = true
	u := spec()
	u.Require = []string{a.ID + ":success"}
	b := enqueue(t, s, u, "upload")
	u.Require = []string{b.ID + ":success"}
	c := enqueue(t, s, u, "eval")
	u.Require = []string{c.ID}
	d := enqueue(t, s, u, "summary")
	f["n"] = fixture("n", a, b, c, d)
	round(t, s, f)
	start(t, s, b, &b.Latest().Main)
	b.Latest().Uncertain = "unconfirmed remote receipt"
	s = reload(t, s)
	a, b, c, d = s.Jobs[a.ID], s.Jobs[b.ID], s.Jobs[c.ID], s.Jobs[d.ID]
	round(t, s, f)
	if a.Result != Succeeded || len(b.Attempts) != 1 || c.Latest() != nil || d.Latest() != nil {
		t.Fatal("replayed uncertain upload")
	}
	confirm(t, b, &b.Latest().Main, Exited, 1)
	b.Latest().Released = true
	round(t, s, f)
	if b.Result != Failed || c.Latest() != nil || d.Latest() != nil {
		t.Fatal("blocked job treated as closed")
	}
	action(t, s, c, "cancel")
	round(t, s, f)
	if d.Latest() == nil {
		t.Fatal("cancelled dependency did not close")
	}
}

func TestStopAndNaturalExitT05(t *testing.T) {
	for _, kind := range []string{"kill", "natural", "bad-checkpoint"} {
		t.Run(kind, func(t *testing.T) {
			s, j := newState(t)
			a := j.assign("n", nil)
			start(t, s, j, &a.Main)
			switch kind {
			case "kill":
				action(t, s, j, "kill")
				confirm(t, j, &a.Main, Exited, 137)
				if j.Result != Cancelled || j.Suspended() {
					t.Fatal(j)
				}
			case "natural":
				j.interrupt("preempt")
				confirm(t, j, &a.Main, Exited, 0)
				if !a.Stop().Done() || j.Result != Succeeded || j.Suspended() {
					t.Fatal(j)
				}
			case "bad-checkpoint":
				action(t, s, j, "pause")
				start(t, s, j, a.Stop())
				confirm(t, j, &a.Main, Exited, 1)
				confirm(t, j, a.Stop(), Exited, 1)
				if j.Result != Failed || j.Suspended() {
					t.Fatal(j)
				}
			}
		})
	}
}

func TestLostCardDoesNotBlockOtherNodeT06T12(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.Node.ID = "n"
	round(t, s, Fleet{"n": fixture("n", a)})
	start(t, s, a, &a.Latest().Main)
	b := enqueue(t, s, spec(), "elsewhere")
	n := fixture("n", a, b)
	n.Hardware.GPUs[0].UUID = "replacement"
	round(t, s, Fleet{"n": n, "other": fixture("other", b)})
	if a.Allocation == nil || a.Allocation.VRAM["card"] == 0 || b.Latest() == nil || b.Latest().Node != "other" {
		t.Fatal("lost or reassigned live allocation")
	}
}
