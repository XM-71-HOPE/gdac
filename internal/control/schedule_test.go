package control

import (
	"encoding/json"
	"testing"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func fixture(node string, jobs ...*Job) Facts {
	prep := map[string]Preparation{}
	for _, j := range jobs {
		prep[j.ID] = Preparation{Instance: j.ID + "-env"}
	}
	return Facts{Session: "process", Hardware: scheduler.Node{ID: node, RAM: 64 * domain.GiB, Concurrent: true,
		GPUs: []domain.GPU{{UUID: "card", VRAM: 16 * domain.GiB}}}, Prepared: prep}
}

func round(t *testing.T, s *State, f Fleet) {
	t.Helper()
	if err := s.Reconcile(f); err != nil {
		t.Fatal(err)
	}
}

func TestFullHandoffT20T21T23(t *testing.T) {
	s, j := newState(t)
	j.Spec.Requires.GPU.VRAM = 12 * domain.GiB
	f := Fleet{"A": fixture("A", j)}
	round(t, s, f)
	main := &j.Latest().Main
	confirm(t, j, main, Ready, 0)
	round(t, s, f)
	if main.Phase != Granted {
		t.Fatal(main)
	}
	confirm(t, j, main, Running, 0)
	spec2 := spec()
	spec2.Name = "B"
	spec2.Requires.GPU.VRAM = 8 * domain.GiB
	spec2.Priority = 5
	spec2.Require = []string{j.ID + ":start"}
	b, err := s.Apply(Action{RequestID: "b", Kind: "submit", Spec: &spec2})
	if err != nil {
		t.Fatal(err)
	}
	f["A"] = fixture("A", j, b)
	round(t, s, f)
	if b.Latest() != nil || s.Handoffs["A"] == nil {
		t.Fatal("did not stage handoff")
	}
	stop := j.Latest().Stop()
	start(t, s, j, stop)
	confirm(t, j, stop, Exited, 0)
	round(t, s, f)
	if b.Latest() != nil {
		t.Fatal("gave away a running claim")
	}
	confirm(t, j, main, Exited, 0)
	round(t, s, f)
	if b.Latest() != nil {
		t.Fatal("gave away an unverified claim")
	}
	j.Latest().Released = true
	// Simulate a new leader loading the durable state.
	data, _ := json.Marshal(s)
	s, err = Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	j, b = s.Jobs[j.ID], s.Jobs[b.ID]
	round(t, s, f)
	if len(b.Attempts) != 1 || len(j.Attempts) != 1 || len(j.Allocation.WaitsFor) != 1 || j.Status() != "preempted" {
		t.Fatalf("handoff not completed: %+v %+v", j, b)
	}
	second := &b.Latest().Main
	start(t, s, b, second)
	confirm(t, b, second, Exited, 0)
	round(t, s, f)
	if len(j.Attempts) != 1 {
		t.Fatal("closed implied released")
	}
	b.Latest().Released = true
	round(t, s, f)
	if len(j.Attempts) != 2 || j.Latest().Main.Kind != "resume" || b.Allocation != nil {
		t.Fatal("did not resume", j, b)
	}
}

func TestReassignmentT64(t *testing.T) {
	s, j := newState(t)
	f := Fleet{"A": fixture("A", j), "B": fixture("B", j)}
	for id, n := range f {
		version := map[string]string{"A": "1.3.0", "B": "1.4.0"}[id]
		n.Prepared[j.ID] = Preparation{Instance: id, Inputs: map[string]Input{"data": {Version: version}}}
	}
	round(t, s, f)
	a := j.Latest()
	if a.Node != "A" {
		t.Fatal(a)
	}
	confirm(t, j, &a.Main, Ready, 0)
	round(t, s, f)
	round(t, s, Fleet{"B": f["B"]})
	if j.Latest() != a {
		t.Fatal("possible launch was reassigned")
	}
	confirm(t, j, &a.Main, Sealed, 0)
	a.Released = true
	round(t, s, f)
	if j.Latest().Node != "B" || j.Inputs["data"].Version != "1.4.0" {
		t.Fatal(j)
	}
	start(t, s, j, &j.Latest().Main)
	confirm(t, j, &j.Latest().Main, Exited, 1)
	j.Latest().Released = true
	round(t, s, f)
	if len(j.Attempts) != 2 || j.Result != Failed {
		t.Fatal("retried after actual start")
	}
}

func TestWhenProtectsUntilGrant(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
	a.Spec.Requires.Node.ID = "A"
	f := Fleet{"A": fixture("A", a)}
	round(t, s, f)
	start(t, s, a, &a.Latest().Main)
	h := spec()
	h.Name = "first"
	h.Requires.Node.ID = "B"
	h.Priority = 10
	h.When = []string{a.ID + ":running"}
	first, err := s.Apply(Action{RequestID: "first", Kind: "submit", Spec: &h})
	if err != nil {
		t.Fatal(err)
	}
	x := spec()
	x.Name = "last"
	x.Priority = 5
	x.Requires.Node.ID = "A"
	last, err := s.Apply(Action{RequestID: "last", Kind: "submit", Spec: &x})
	if err != nil {
		t.Fatal(err)
	}
	f["B"] = fixture("B", first)
	f["A"] = fixture("A", a, last)
	for range 2 {
		round(t, s, f)
	}
	if first.Latest() == nil || a.Latest().Stop() != nil {
		t.Fatal("preempted when target before first grant")
	}
	confirm(t, first, &first.Latest().Main, Ready, 0)
	round(t, s, f)
	if first.Latest().Main.Phase != Granted || a.Latest().Stop() == nil {
		t.Fatal("protected when target after grant")
	}
}
