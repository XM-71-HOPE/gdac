package control

import (
	"encoding/json"
	"testing"

	"gdac/internal/scheduler"
)

func TestNodePolicyEdits(t *testing.T) {
	s, _ := Decode(nil)
	f := Fleet{"box": {Session: "first", Policy: &NodePolicy{}}, "entry": {Session: "other"}}
	a := Action{Kind: "node-policy", RequestID: "toggle", Node: &NodeEdit{ID: "box", Session: "first",
		NodePolicy: NodePolicy{Concurrent: new(true)}}}
	if err := s.ApplyNodePolicy(a, f); err != nil {
		t.Fatal(err)
	}
	// A lost response can be retried without reversing a more recent edit.
	b := Action{Kind: "node-policy", RequestID: "edit", Node: &NodeEdit{ID: "box", Session: "first",
		NodePolicy: NodePolicy{Revision: 1, Concurrent: new(false), AcceptAutoTransfer: new(false)}}}
	if err := s.ApplyNodePolicy(b, f); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyNodePolicy(a, f); err != nil || s.NodePolicies["box"].Revision != 2 {
		t.Fatal("duplicate edit", err)
	}
	reject := func(a Action) {
		t.Helper()
		if err := s.ApplyNodePolicy(a, f); err == nil {
			t.Fatalf("accepted %+v", a.Node)
		}
	}
	a.RequestID = "stale"
	reject(a)
	a.Node.Revision = 2
	a.Node.Session = "previous-session"
	reject(a)
	a.Node.Session = ""
	a.RequestID = "toggle"
	reject(a)
	a.RequestID = "offline"
	a.Node.ID = "gone"
	reject(a)
	a.Node.ID = "entry"
	reject(a)
	a.Node.ID = "box"
	for _, labels := range [][]string{{"duplicate", "duplicate"}, {"bad,split"}, {"\x1b[2J"}, {""}} {
		a.Node.Labels = &labels
		reject(a)
	}
	clear := []string{}
	a.Node.NodePolicy = NodePolicy{Labels: &clear}
	if err := s.ApplyNodePolicy(a, f); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	s, err = Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	n := Facts{Hardware: scheduler.Node{Concurrent: true, Backfill: true, Labels: []string{"old"}}}
	s.NodePolicies["box"].ApplyTo(&n)
	if n.Hardware.Concurrent || !n.Hardware.Backfill || !n.DeclineAuto || len(n.Hardware.Labels) != 0 || n.Policy.Revision != 3 {
		t.Fatalf("lost changes or overrode unrelated defaults: %+v", n)
	}
}

func TestNodePolicyPreservesClaims(t *testing.T) {
	s, _ := Decode(nil)
	n := Facts{Session: "active", Policy: &NodePolicy{}, Hardware: scheduler.Node{Concurrent: true, Labels: []string{"lab"}}}
	for _, id := range []string{"a", "b", "c"} {
		s.Jobs[id] = &Job{ID: id, Started: true, Allocation: &scheduler.Allocation{}, Attempts: []*Attempt{{Node: "box"}}}
	}
	edit := func(id string, p NodePolicy) error {
		return s.ApplyNodePolicy(Action{Kind: "node-policy", RequestID: id, Node: &NodeEdit{ID: "box", NodePolicy: p}}, Fleet{"box": n})
	}
	disable := NodePolicy{Concurrent: new(false)}
	s.Jobs["a"].Allocation.WaitsFor = []string{"c"}
	s.Jobs["b"].Allocation.WaitsFor = []string{"c"}
	if edit("parallel-recoveries", disable) == nil {
		t.Fatal("two jobs need to recover together")
	}
	s.Jobs["a"].Allocation.WaitsFor = []string{"b"}
	if err := edit("chain", disable); err != nil {
		t.Fatal(err)
	}
	j := s.Jobs["a"]
	j.Allocation, j.Intent = nil, Pause
	j.Spec.Requires.Node.Labels = []string{"lab"}
	if edit("remove", NodePolicy{Labels: &[]string{}}) == nil {
		t.Fatal("stranded a paused job")
	}
	if err := edit("add", NodePolicy{Labels: &[]string{"lab", "new"}}); err != nil {
		t.Fatal(err)
	}
	s.Handoffs = map[string]*Handoff{"box": {}}
	if edit("in-flight", disable) == nil {
		t.Fatal("changed concurrency during handoff")
	}
}
