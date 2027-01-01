package scheduler

import (
	"encoding/json"
	"reflect"
	"testing"

	"gdac/internal/domain"
)

func TestUsageWireT06b(t *testing.T) {
	for _, u := range []Usage{
		{}, {RAM: 1024}, {RAMStatus: RAMComplete}, {RAMStatus: RAMComplete, RAM: 2048},
		{RAMStatus: RAMPartial, RAMLowerBound: 1024}, {RAMStatus: RAMUnknown, VRAM: map[string]domain.Bytes{"g0": 2048}},
	} {
		b, err := json.Marshal(u)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		var got Usage
		if json.Unmarshal(b, &fields) != nil || json.Unmarshal(b, &got) != nil || !reflect.DeepEqual(got, u) {
			t.Fatal(string(b), got)
		}
		if (fields["ram"] != nil) != (u.RAMStatus == RAMComplete || u.RAMStatus == "") ||
			(fields["ram_lower_bound"] != nil) != (u.RAMStatus == RAMPartial) {
			t.Fatal(string(b))
		}
	}
}

func TestPartialRAMChargedOnceT06b(t *testing.T) {
	for _, bound := range []domain.Bytes{2 * gb, 12 * gb} {
		n := node("N", 16)
		a := claim("A.1", 1, 8)
		a.RAM = 8 * gb
		n.Allocations["A"] = a
		n.External.RAM = 18 * gb
		n.Measured = map[string]Usage{
			"A.1":   {RAMStatus: RAMPartial, RAMLowerBound: bound},
			"stale": {RAMStatus: RAMComplete, RAM: 10 * gb},
		}
		r := req("B", 0, 4)
		r.Requires.RAM = n.RAM - n.External.RAM + bound - max(bound, a.RAM)
		p := plan(t, []Node{n}, r)
		checkJobs(t, p, "B")
		if p.Nodes["N"].Peak.RAM != r.Requires.RAM+max(bound, a.RAM) {
			t.Fatal(p)
		}
		r.Requires.RAM++
		checkJobs(t, plan(t, []Node{n}, r))
		r.Priority, r.CanPreempt, r.Requires.RAM = 10, true, n.RAM-n.External.RAM+bound
		checkJobs(t, plan(t, []Node{n}, r), "B")
		r.Requires.RAM++
		checkJobs(t, plan(t, []Node{n}, r))
		if n.External.RAM != 18*gb || n.Measured["A.1"].RAMLowerBound != bound {
			t.Fatal("mutated snapshot")
		}
	}
}

func TestInconsistentRAMSample(t *testing.T) {
	for _, u := range []Usage{
		{RAMStatus: RAMUnknown, RAM: 1}, {RAMStatus: RAMPartial, RAM: 1, RAMLowerBound: 2},
		{RAMStatus: RAMComplete, RAMLowerBound: 1}, {RAMStatus: "invalid"}, {RAMLowerBound: -1},
	} {
		n := node("N", 16)
		n.Measured = map[string]Usage{"active": u}
		if _, err := Schedule(Snapshot{Nodes: []Node{n}}); err == nil {
			t.Fatal("accepted inconsistent measurement before ledger attachment", u)
		}
	}
	n := node("N", 16)
	n.External = Usage{RAMStatus: RAMUnknown}
	if _, err := Schedule(Snapshot{Nodes: []Node{n}}); err == nil {
		t.Fatal("treated an unknown node total as zero")
	}
}
