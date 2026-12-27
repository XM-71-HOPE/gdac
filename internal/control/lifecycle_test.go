package control

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"gdac/internal/domain"
)

func spec() domain.Spec {
	return domain.Spec{Name: "train", Commands: domain.Commands{Start: "start", Interrupt: "interrupt", Resume: "resume"},
		Requires: domain.JobRequirements{Requirements: domain.Requirements{RAM: domain.GiB, GPU: domain.GPURequest{VRAM: domain.GiB}}}}
}

func newState(t *testing.T) (*State, *Job) {
	t.Helper()
	s, _ := Decode(nil)
	c := spec()
	j, err := s.Apply(Action{RequestID: "s", Kind: "submit", Spec: &c})
	if err != nil {
		t.Fatal(err)
	}
	return s, j
}
func online(string) bool { return true }
func confirm(t *testing.T, j *Job, c *Command, p Phase, code int) {
	t.Helper()
	r := Report{Attempt: j.Latest().ID, Command: c.ID, Owner: "process", Phase: p, Code: code}
	if err := j.Observe(r); err != nil {
		t.Fatal(c.ID, p, err)
	}
	if err := j.Observe(r); err != nil {
		t.Fatal("duplicate report:", err)
	}
}
func start(t *testing.T, s *State, j *Job, c *Command) {
	t.Helper()
	confirm(t, j, c, Ready, 0)
	if err := s.Grant(j, c, online); err != nil {
		t.Fatal(c.ID, err)
	}
	confirm(t, j, c, Running, 0)
}
func action(t *testing.T, s *State, j *Job, k string) {
	t.Helper()
	if _, err := s.Apply(Action{RequestID: fmt.Sprint("u", len(s.Requests)), Job: j.ID, Kind: k}); err != nil {
		t.Fatal(k, err)
	}
	j.reconcileIntent()
}

func TestSubmissionAndGrantT01T03T15(t *testing.T) {
	s, j := newState(t)
	v := spec()
	a := Action{RequestID: "s", Kind: "submit", Spec: &v}
	if duplicate, err := s.Apply(a); err != nil || duplicate != j {
		t.Fatal("failed to deduplicate")
	}
	v.Commands.Start = "echo x"
	if _, err := s.Apply(a); err == nil {
		t.Fatal("accepted conflicting command")
	}
	v = spec()
	v.Name = "another"
	a.RequestID = "b"
	if other, err := s.Apply(a); err != nil || other.ID == j.ID {
		t.Fatal("different submissions merged")
	}
	dep := &Job{Spec: domain.Spec{Require: []string{j.ID + ":start"}}}
	first := j.assign("n", []string{"g"})
	confirm(t, j, &first.Main, Ready, 0)
	if s.WaitingFor(dep, online) == "" {
		t.Fatal("preflight treated as start")
	}
	action(t, s, j, "cancel")
	if err := s.Grant(j, &first.Main, online); err == nil || j.Result != Cancelled || j.ClosedAt == 0 {
		t.Fatal("cancel lost race")
	}
	dep.Spec.Require = []string{j.ID}
	if s.WaitingFor(dep, online) != "" {
		t.Fatal("default dependency is closed")
	}
	dep.Spec.Require = []string{j.ID + ":success"}
	if s.WaitingFor(dep, online) == "" {
		t.Fatal("cancel treated as success")
	}
}

func TestInterruptIntentT04T50T51T52T53(t *testing.T) {
	for _, reason := range []string{"pause", "preempt"} {
		for _, intent := range []Intent{Pause, Run, Cancel} {
			t.Run(reason+"/"+string(intent), func(t *testing.T) {
				s, j := newState(t)
				old := j.assign("n", nil)
				start(t, s, j, &old.Main)
				if reason == "pause" {
					action(t, s, j, "pause")
				} else {
					j.interrupt(reason)
				}
				start(t, s, j, old.Stop())
				action(t, s, j, "resume")
				if intent != Run {
					action(t, s, j, string(intent))
				}
				confirm(t, j, old.Stop(), Exited, 0)
				if old.AllDone() || j.Suspended() {
					t.Fatal("interruption completed before process exit")
				}
				confirm(t, j, &old.Main, Exited, 0)
				if !j.Suspended() || j.ClosedAt != 0 || old.Interrupted != reason || len(old.Stops) != 1 || j.Intent != intent {
					t.Fatal(j)
				}
				if intent == Cancel {
					if _, err := s.Apply(Action{RequestID: "no", Kind: "resume", Job: j.ID}); err == nil {
						t.Fatal("undid cancellation")
					}
					r := j.assign("n", nil)
					if r.Main.Kind != "resume" {
						t.Fatal(r)
					}
					confirm(t, j, &r.Main, Ready, 0)
					if err := s.Grant(j, &r.Main, online); err != nil {
						t.Fatal(err)
					}
					j.reconcileIntent()
					if r.Stop() != nil {
						t.Fatal("stopped before running")
					}
					confirm(t, j, &r.Main, Running, 0)
					j.reconcileIntent()
					action(t, s, j, "cancel")
					if len(r.Stops) != 1 || r.Stop().Reason != "cancel" {
						t.Fatal(r)
					}
					start(t, s, j, r.Stop())
					confirm(t, j, &r.Main, Exited, 0)
					confirm(t, j, r.Stop(), Exited, 0)
					if j.Result != Cancelled || j.ClosedAt == 0 {
						t.Fatal(j)
					}
					if err := j.Observe(Report{Attempt: old.ID, Command: old.Main.ID, Phase: Exited, Owner: "process"}); err == nil {
						t.Fatal("accepted old event")
					}
				}
			})
		}
	}
}

func TestFailedCancelT58(t *testing.T) {
	s, j := newState(t)
	j.Spec.Commands.OnFailure = "notify"
	a := j.assign("n", nil)
	start(t, s, j, &a.Main)
	action(t, s, j, "cancel")
	start(t, s, j, a.Stop())
	confirm(t, j, a.Stop(), Exited, 1)
	action(t, s, j, "cancel")
	if len(a.Stops) != 1 || a.OnFailure != nil || j.Result != "" || j.ClosedAt != 0 {
		t.Fatal("failure must remain local to the operation")
	}
	action(t, s, j, "retry-cancel")
	if len(a.Stops) != 2 {
		t.Fatal("explicit retry not issued")
	}
	start(t, s, j, a.Stop())
	confirm(t, j, &a.Main, Exited, 0)
	confirm(t, j, a.Stop(), Exited, 1)
	if j.Result != Failed || a.OnFailure == nil || j.ClosedAt == 0 {
		t.Fatal(j)
	}
}

func TestFinalizeAndFailureT54T60(t *testing.T) {
	s, j := newState(t)
	j.Spec.Commands.Finalize = "upload"
	j.Spec.Commands.OnFailure = "notify"
	a := j.assign("n", nil)
	start(t, s, j, &a.Main)
	confirm(t, j, &a.Main, Exited, 0)
	if j.Result != "" || j.ClosedAt != 0 || a.Finalize.Phase != Planned {
		t.Fatal(j)
	}
	for _, kind := range []string{"pause", "resume", "cancel"} {
		if _, err := s.Apply(Action{RequestID: kind, Kind: kind, Job: j.ID}); err == nil {
			t.Fatal(kind)
		}
	}
	confirm(t, j, a.Finalize, Ready, 0)
	if s.Grant(j, a.Finalize, func(string) bool { return false }) == nil {
		t.Fatal("offline finalize")
	}
	start(t, s, j, a.Finalize)
	confirm(t, j, a.Finalize, Exited, 7)
	if j.Result != Failed || j.ClosedAt == 0 || a.OnFailure == nil || a.Released {
		t.Fatal(j)
	}
	failure := a.OnFailure
	start(t, s, j, failure)
	confirm(t, j, failure, Exited, 7)
	if a.OnFailure != failure || j.Problem != "finalize failed" || j.Result != Failed {
		t.Fatal(j)
	}
}

func TestGrantedBeforeCancelT66T67(t *testing.T) {
	s, j := newState(t)
	a := j.assign("n", nil)
	confirm(t, j, &a.Main, Ready, 0)
	if err := s.Grant(j, &a.Main, online); err != nil {
		t.Fatal(err)
	}
	action(t, s, j, "cancel")
	if j.Result != "" || j.ClosedAt != 0 || j.Started || a.Main.Phase != Granted {
		t.Fatal(j)
	}
	confirm(t, j, &a.Main, Running, 0)
	j.reconcileIntent()
	if a.Stop() == nil || a.Stop().Reason != "cancel" {
		t.Fatal("cancel not reconciled")
	}
}

func TestClosedAtFinalizeT54T60(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, j := newState(t)
		j.Spec.Commands.Finalize = "upload"
		j.Spec.Commands.OnFailure = "notify"
		f := Fleet{"n": fixture("n", j)}
		round(t, s, f)
		a := j.Latest()
		start(t, s, j, &a.Main)
		confirm(t, j, &a.Main, Exited, 0)
		start(t, s, j, a.Finalize)
		time.Sleep(123 * time.Millisecond)
		closed := time.Now().UnixMilli()
		confirm(t, j, a.Finalize, Exited, 1)
		if j.Result != Failed || j.ClosedAt != closed || j.Allocation == nil {
			t.Fatalf("closure while failure handling is pending: %+v", j)
		}
		time.Sleep(time.Hour)
		s = reload(t, s)
		j = s.Jobs[j.ID]
		a = j.Latest()
		confirm(t, j, a.Finalize, Exited, 1)
		start(t, s, j, a.OnFailure)
		confirm(t, j, a.OnFailure, Exited, 0)
		a.Released = true
		round(t, s, f)
		if j.ClosedAt != closed || j.Allocation != nil {
			t.Fatal("release or reconciliation changed closure", j)
		}
	})
}

func TestClosedAtCancelT03(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, queued := newState(t)
		cancel := Action{Kind: "cancel", Job: queued.ID, RequestID: "never-started"}
		time.Sleep(321 * time.Millisecond)
		if _, err := s.Apply(cancel); err != nil {
			t.Fatal(err)
		}
		cancelled := time.Now().UnixMilli()
		data, err := json.Marshal(queued)
		if err != nil || !bytes.Contains(data, fmt.Appendf(nil, `"closed_at":%d`, cancelled)) {
			t.Fatalf("closed_at missing or wrong unit: %s (%v)", data, err)
		}
		time.Sleep(time.Minute)
		s = reload(t, s)
		got, err := s.Apply(cancel)
		if err != nil || got.Started || got.Result != Cancelled || got.ClosedAt != cancelled {
			t.Fatal("replayed cancellation", got, err)
		}
	})
}

func TestLegacyClosedAtUnknown(t *testing.T) {
	s, err := Decode([]byte(`{"jobs":{"old":{"id":"old","result":"succeeded"}},"requests":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	round(t, s, nil)
	open := enqueue(t, s, spec(), "open")
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if s.Jobs["old"].Result != Succeeded || open.Result != "" || bytes.Contains(data, []byte(`"closed_at"`)) {
		t.Fatalf("unknown closure time must stay absent: %s", data)
	}
}
