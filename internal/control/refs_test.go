package control

import (
	"strings"
	"testing"
)

func TestNamesReceiptsAndDependencies(t *testing.T) {
	s, j := newState(t)
	if len(j.ID) != 32 || j.Sequence != 1 {
		t.Fatal(j)
	}
	v := spec()
	second := Action{Kind: "submit", Spec: &v, RequestID: "again"}
	if _, err := s.Apply(second); err == nil {
		t.Fatal("accepted duplicate open name")
	}
	d := spec()
	d.Name = "eval"
	d.Require = []string{"train:success", j.ID[:8]}
	d.When = []string{"train:running"}
	a := Action{Kind: "submit", RequestID: "dependent", Spec: &d}
	dep, err := s.Apply(a)
	if err != nil || dep.Spec.Require[0] != j.ID+":success" || dep.Spec.Require[1] != j.ID+":closed" || dep.Spec.When[0] != j.ID+":running" || d.When[0] != "train:running" {
		t.Fatal(dep, err)
	}
	if _, err := s.Apply(Action{Kind: "rename", Job: j.ID[:8], RequestID: "rename", Name: "中文 训练"}); err != nil {
		t.Fatal(err)
	}
	cancel := Action{Kind: "cancel", Job: "中文 训练", RequestID: "cancel"}
	if _, err = s.Apply(cancel); err != nil {
		t.Fatal(err)
	}
	v.Name = cancel.Job
	s = reload(t, s)
	next, err := s.Apply(second)
	if err != nil || next.ID == j.ID || next.Sequence != 3 {
		t.Fatal(next, err)
	}
	if old, err := s.Apply(cancel); err != nil || old.ID != j.ID || next.Intent != Run {
		t.Fatal("retry retargeted", old, err)
	}
	if old, err := s.Apply(a); err != nil || old.Spec.When[0] != j.ID+":running" {
		t.Fatal("dependency rebound", old, err)
	}
	if got, err := ResolveJob(s.Jobs, cancel.Job); err != nil || got.ID != next.ID {
		t.Fatal(got, err)
	}
}
func TestRefAmbiguity(t *testing.T) {
	jobs := map[string]*Job{}
	for _, end := range []string{"a", "b"} {
		id := strings.Repeat("0", 31) + end
		jobs[id] = &Job{ID: id}
	}
	legacy := &Job{ID: "job-1", Spec: spec()}
	legacy.Spec.Name = "00000000"
	jobs[legacy.ID] = legacy
	if _, err := ResolveJob(jobs, "00000000"); err == nil {
		t.Fatal("accepted ambiguous prefix")
	}
	for _, ref := range []string{"job-1", "@00000000"} {
		if j, err := ResolveJob(jobs, ref); err != nil || j != legacy {
			t.Fatal(ref, j, err)
		}
	}
}
