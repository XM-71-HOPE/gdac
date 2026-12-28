package control

import (
	"testing"

	"gdac/internal/packages"
	"gdac/internal/scheduler"
)

func TestForgetNodeT78(t *testing.T) {
	s, _ := Decode(nil)
	s.Jobs = map[string]*Job{
		"paused":    {Started: true, Intent: Pause, Attempts: []*Attempt{{Node: "gone", Released: true, Interrupted: "pause"}}},
		"preempted": {Started: true, Allocation: &scheduler.Allocation{}, Attempts: []*Attempt{{Node: "gone", Released: true, Interrupted: "preempt"}}},
		"starting":  {Allocation: &scheduler.Allocation{}, Attempts: []*Attempt{{ID: "pending", Node: "gone", Uncertain: "disconnected"}}},
		"rejected":  {Attempts: []*Attempt{{Node: "gone", Released: true}}},
		"untouched": {Started: true, Attempts: []*Attempt{{Node: "other"}}},
		"finished":  {Result: Succeeded, ClosedAt: 10, Attempts: []*Attempt{{Node: "gone", Released: true}}},
		"hook":      {Result: Failed, Problem: "original", ClosedAt: 20, Allocation: &scheduler.Allocation{}, Attempts: []*Attempt{{Node: "gone", OnFailure: &Command{Phase: Ready, Kind: "on_failure", Owner: "gone"}}}},
	}
	s.Handoffs = map[string]*Handoff{"gone": {}, "other": {}}
	s.Storage = map[string]*StorageOperation{"gone": {}, "other": {ID: "inflight", Kind: "delete"}}
	s.Catalog = Catalog{
		Versions:  map[string]*Version{"ref": {Input: Input{Digest: "d"}, Replicas: map[string]Replica{"gone": {Pinned: true}, "other": {}}}},
		Transfers: map[string]*Transfer{"a": {Source: "gone"}, "b": {Target: "gone"}, "c": {Target: "other"}, "done": {Target: "gone", Done: true}},
		Pruning: map[string]Protection{
			"1": {ID: "inflight", Target: "other", Verifier: "gone"},
			"2": {ID: "old", Target: "gone"},
			"3": {ID: "pending", Verifier: "gone", Target: "third"},
			"4": {ID: "prep", Target: "third", Keep: "gone", Verifier: "other"},
		},
	}
	s.ForgetNode("gone")
	s.ForgetNode("gone")
	for _, id := range []string{"paused", "preempted", "starting"} {
		j := s.Jobs[id]
		if j.Result != Failed || j.Problem != NodeForgotten || j.ClosedAt == 0 || !j.Latest().Forgotten || j.Allocation != nil || j.Revision != 1 {
			t.Fatal(id, j)
		}
	}
	j := s.Jobs["starting"]
	if j.Started || j.Latest().Released || j.Latest().Uncertain == "" || j.Observe(Report{Attempt: "pending"}) == nil {
		t.Fatal(j)
	}
	for _, id := range []string{"finished", "untouched", "rejected"} {
		if j := s.Jobs[id]; j.Revision != 0 || j.Latest().Forgotten {
			t.Fatal(id, j)
		}
	}
	j = s.Jobs["hook"]
	if j.Problem != "original" || j.ClosedAt != 20 || j.Allocation != nil || s.Grant(j, j.Latest().OnFailure, func(string) bool { return true }) == nil {
		t.Fatal(j)
	}
	v := s.Catalog.Versions["ref"]
	if v.Digest != "d" || len(v.Replicas) != 1 || s.Handoffs["gone"] != nil || s.Handoffs["other"] == nil || s.Storage["gone"] != nil || len(s.Catalog.Pruning) != 1 || s.Catalog.Pruning["1"].ID != "inflight" {
		t.Fatal(s)
	}
	for id, tr := range s.Catalog.Transfers {
		if tr.Done != (id != "c") || (tr.Error == NodeForgotten) != (id == "a" || id == "b") {
			t.Fatal(id, tr)
		}
	}
}

func TestReplicaAvailabilityT79(t *testing.T) {
	r := Replica{}
	r.RecordCheck(packages.Corrupted, "manifest mismatch")
	r.RecordCheck(packages.Unknown, "offline")
	if r.Integrity != packages.Corrupted || r.Availability != "unavailable" || r.Invalid == "" {
		t.Fatal(r)
	}
	r.RecordCheck(packages.Healthy, "")
	if r.Integrity != packages.Healthy || r.Availability != "available" || r.Invalid != "" {
		t.Fatal(r)
	}
}
