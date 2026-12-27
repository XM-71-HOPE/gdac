package control

import (
	"reflect"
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

func TestDescribeJob(t *testing.T) {
	s, _ := Decode(nil)
	v := spec()
	v.Description = "initial notes"
	submit := Action{Kind: "submit", RequestID: "submit", Spec: &v}
	j, err := s.Apply(submit)
	if err != nil || j.Spec.Description != v.Description {
		t.Fatal("submit", j, err)
	}
	v.Description = "different notes"
	if _, err := s.Apply(submit); err == nil {
		t.Fatal("same submission ID accepted different notes")
	}
	if _, err := ResolveJob(s.Jobs, "initial notes"); err == nil {
		t.Fatal("resolved description as a job reference")
	}
	f := Fleet{"n": fixture("n", j)}
	before := s.Snapshot(f)
	edit := Action{Kind: "describe", RequestID: "edit", Job: "@train", Description: "  训练\n\t$GDAC_JOB_ID  "}
	if _, err := s.Apply(edit); err != nil {
		t.Fatal(err)
	}
	s = reload(t, s)
	j = s.Jobs[j.ID]
	if j.Spec.Description != edit.Description || j.Spec.Commands != v.Commands || !reflect.DeepEqual(s.Snapshot(f), before) {
		t.Fatalf("description lost or execution changed: %+v", j)
	}
	round(t, s, f)
	start(t, s, j, &j.Latest().Main)
	clear := Action{Kind: "describe", RequestID: "clear", Job: j.ID[:8]}
	if _, err := s.Apply(clear); err != nil || j.Spec.Description != "" || j.Status() != "running" {
		t.Fatal("clear on running job", j, err)
	}
	rev := j.Revision
	if _, err := s.Apply(edit); err != nil || j.Spec.Description != "" || j.Revision != rev {
		t.Fatal("replayed edit overwrote a newer change", j, err)
	}
	edit.Description = "changed"
	if _, err := s.Apply(edit); err == nil {
		t.Fatal("same edit ID accepted different notes")
	}
}

func TestDescribeRejectsInvalidOrClosedEdits(t *testing.T) {
	s, j := newState(t)
	reject := func(a Action) {
		t.Helper()
		rev := j.Revision
		if _, err := s.Apply(a); err == nil || j.Revision != rev || j.Spec.Description != "" {
			t.Fatalf("accepted or partially applied %+v", a)
		}
		if _, ok := s.Requests[a.RequestID]; ok {
			t.Fatal("persisted receipt for failed action")
		}
	}
	edit := Action{Kind: "describe", RequestID: "edit", Job: j.ID, Description: "\x1b[2J"}
	reject(edit)
	edit.Description = "new"
	reject(Action{Kind: "pause", RequestID: "pause", Job: j.ID, Description: "wrong action"})
	reject(Action{Kind: "describe", RequestID: "mixed", Job: j.ID, Name: "wrong field"})
	j.Spec.Commands.Finalize = "upload"
	a := j.assign("n", nil)
	start(t, s, j, &a.Main)
	confirm(t, j, &a.Main, Exited, 0)
	reject(edit)
	start(t, s, j, a.Finalize)
	confirm(t, j, a.Finalize, Exited, 0)
	reject(edit)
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
