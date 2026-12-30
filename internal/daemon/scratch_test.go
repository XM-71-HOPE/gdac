package daemon

import (
	"testing"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/runtime"
)

func scratchState() (*control.State, *control.Job, *control.Attempt) {
	a := &control.Attempt{ID: "job-a1", Node: "rent", Instance: "inst", Main: control.Command{ID: "job-a1-start", Kind: "start", Phase: control.Exited}}
	j := &control.Job{ID: "job", Started: true, Revision: 12, Result: control.Succeeded, Attempts: []*control.Attempt{a}}
	return &control.State{Jobs: map[string]*control.Job{j.ID: j}}, j, a
}

func TestScratchNeedsReleaseT89(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*control.Job, *control.Attempt)
	}{
		{"closed", func(j *control.Job, a *control.Attempt) { a.Released = false }},
		{"forgotten", func(j *control.Job, a *control.Attempt) { a.Forgotten = true }},
		{"unknown", func(j *control.Job, a *control.Attempt) { a.Uncertain = "release pending: unknown" }},
		{"missing instance", func(j *control.Job, a *control.Attempt) { a.Instance = "" }},
		{"waiting for hook", func(j *control.Job, a *control.Attempt) { j.Result = "" }},
		{"main alive", func(j *control.Job, a *control.Attempt) { a.StopFailed = true; a.Main.Phase = control.Running }},
		{"interrupt", func(j *control.Job, a *control.Attempt) { a.Stops = []*control.Command{{Phase: control.Running}} }},
		{"incomplete", func(j *control.Job, a *control.Attempt) { a.Stops = []*control.Command{nil} }},
		{"finalize", func(j *control.Job, a *control.Attempt) { a.Finalize = &control.Command{Phase: control.Ready} }},
		{"on failure", func(j *control.Job, a *control.Attempt) { a.OnFailure = &control.Command{Phase: control.Granted} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, j, a := scratchState()
			a.Released = true
			tc.change(j, a)
			if got := releasedScratch(st, "rent", []string{a.ID}); len(got) != 0 {
				t.Fatalf("premature cleanup: %+v", got)
			}
		})
	}
	for _, reason := range []string{"pause", "preempt", "sealed"} {
		st, j, a := scratchState()
		a.Released = true
		j.Result = ""
		if reason == "sealed" {
			a.Main.Phase = control.Sealed
		} else {
			a.Interrupted = reason
		}
		if got := releasedScratch(st, "rent", []string{a.ID}); len(got) != 1 {
			t.Errorf("missing %s proof", reason)
		}
	}
}

func TestScratchWorkerReconciliationT89b(t *testing.T) {
	st, j, a := scratchState()
	ids := []string{a.ID}
	q := scratchQueue{ask: make(chan []string, 1), answer: make(chan map[string]runtime.ScratchOwner, 1)}
	q.ask <- ids
	if got := q.request(); len(got) != 1 {
		t.Fatal(got)
	}
	// A lost poll or failed commit does not consume the outstanding
	// lookup. A later, successful poll can still reject stale evidence.
	e := attemptEvidence{Job: j.ID, Attempt: a.ID, Released: true, Revision: j.Revision - 1}
	if err := recordEvidence(st, "rent", "session", e); err != nil {
		t.Fatal(err)
	}
	q.confirm(releasedScratch(st, "rent", q.request()))
	if got := <-q.answer; len(got) != 0 {
		t.Fatal("stale release accepted", got)
	}
	e.Revision = j.Revision
	if err := recordEvidence(st, "rent", "session", e); err != nil {
		t.Fatal(err)
	}
	// Assume the release committed but the poll response was lost.
	// Normal scoped polls no longer include the closed job.
	if v := scopedView(st, cluster.View{}, "rent", control.Fleet{}, true); len(v.State.Jobs) != 0 {
		t.Fatal("expected omitted job")
	}
	want := runtime.ScratchOwner{Node: a.Node, Job: j.ID, Attempt: a.ID, Instance: a.Instance}
	if got := releasedScratch(st, "rent", ids); got[a.ID] != want {
		t.Fatalf("lost confirmation: %v", got)
	}
	j.Result = ""
	a.Interrupted = "pause"
	j.Instance = "new"
	j.Attempts = append(j.Attempts, &control.Attempt{ID: "job-a2", Node: "rent", Instance: "new", Main: control.Command{Phase: control.Running}})
	ids = append(ids, "job-a2", "job-a1/../", "other-a1", "job-a0", "job-a01", "job-a9")
	if got := releasedScratch(st, "rent", ids); len(got) != 1 || got[a.ID] != want {
		t.Fatalf("wrong attempt: %+v", got)
	}
	if got := releasedScratch(st, "elsewhere", ids); len(got) != 0 {
		t.Fatal("cross-node lookup", got)
	}
	if got := releasedScratch(st, "rent", append(ids, make([]string, scratchBatchSize)...)); len(got) != 0 {
		t.Fatal("oversized lookup", got)
	}
}

func TestScratchBackoffT89b(t *testing.T) {
	var retry scratchRetry
	now := time.Now()
	for _, n := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		retry = retry.failed(now)
		if retry.after.Sub(now) != time.Duration(n)*time.Second {
			t.Fatal(retry)
		}
		now = retry.after
	}
}
