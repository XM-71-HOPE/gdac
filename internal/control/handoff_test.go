package control

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func twoCards(jobs ...*Job) Fleet {
	n := fixture("n", jobs...)
	n.Hardware.GPUs = append(n.Hardware.GPUs, domain.GPU{UUID: "small", VRAM: 4 * domain.GiB})
	zero := 0
	n.Policy = &NodePolicy{PreparationLookahead: &zero}
	return Fleet{"n": n}
}

func handoffJob(t *testing.T, s *State, f Fleet, name string, vram, ram domain.Bytes, priority domain.Priority) *Job {
	t.Helper()
	v := spec()
	v.Priority = priority
	v.Requires.RAM = ram * domain.GiB
	v.Requires.GPU.VRAM = vram * domain.GiB
	j := enqueue(t, s, v, name)
	f["n"].Prepared[j.ID] = Preparation{Instance: j.ID + "-env"}
	return j
}

func training(t *testing.T, ram domain.Bytes) (*State, Fleet, *Job) {
	t.Helper()
	s, a := newState(t)
	a.Spec.Requires.GPU.VRAM = 16 * domain.GiB
	a.Spec.Requires.RAM = ram * domain.GiB
	f := twoCards(a)
	round(t, s, f)
	start(t, s, a, &a.Latest().Main)
	return s, f, a
}

func TestLongInterruptionT86(t *testing.T) {
	for _, mode := range []string{"pause", "preempt"} {
		for _, arrival := range []string{"same round", "during interrupt"} {
			t.Run(mode+"/"+arrival, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s, f, a := training(t, 24)
					var b, l *Job
					if mode == "preempt" {
						b = handoffJob(t, s, f, "image", 16, 48, 10)
					} else {
						action(t, s, a, "pause")
					}
					if arrival == "same round" {
						l = handoffJob(t, s, f, "inference", 4, 16, 1)
					}
					round(t, s, f)
					x := a.Latest()
					stop := x.Stop()
					if stop == nil || stop.Reason != mode {
						t.Fatal(stop)
					}
					start(t, s, a, stop)
					if l == nil {
						time.Sleep(4 * time.Minute)
						l = handoffJob(t, s, f, "inference", 4, 16, 1)
						delete(f["n"].Prepared, l.ID)
						if !slices.Contains(s.PreparationOrder("n", f), l.ID) {
							t.Fatal("idle card did not get a preparation slot")
						}
						f["n"].Prepared[l.ID] = Preparation{Instance: "prepared"}
						round(t, s, f)
						time.Sleep(4 * time.Minute)
					} else {
						time.Sleep(8 * time.Minute)
					}
					if l.Latest() == nil || !slices.Equal(l.Latest().GPUs, []string{"small"}) || l.Latest().Main.Phase != Planned {
						t.Fatalf("expected independent assignment, got %+v", l.Latest())
					}
					confirm(t, l, &l.Latest().Main, Ready, 0)
					round(t, s, f)
					if l.Latest().Main.Phase != Granted {
						t.Fatal("did not grant independent start")
					}
					confirm(t, l, &l.Latest().Main, Running, 0)
					check := func(reason string) {
						t.Helper()
						round(t, s, f)
						if got := x.InterruptWait(); got != reason {
							t.Fatalf("got %q want %q", got, reason)
						}
						if x.Kill || len(x.Stops) != 1 || x.Stop() != stop || a.Allocation == nil || a.Allocation.Attempt != x.ID || b != nil && b.Latest() != nil || len(l.Attempts) != 1 {
							t.Fatal("handoff advanced, repeated or lost a claim")
						}
					}
					check("waiting for interrupt script")
					confirm(t, a, stop, Exited, 0)
					check("waiting for main command to exit")
					if a.Status() == "running" {
						t.Fatal("a stopping attempt is not a running dependency")
					}
					confirm(t, a, &x.Main, Exited, 0)
					check("waiting for resource verification")
					x.Released = true
					round(t, s, f)
					if x.InterruptWait() != "" || len(s.Handoffs) > 0 || len(l.Attempts) != 1 || l.Allocation.Attempt != l.Latest().ID {
						t.Fatal("independent attempt changed")
					}
					if b != nil && (b.Latest() == nil || len(a.Allocation.WaitsFor) != 1 || a.Allocation.WaitsFor[0] != b.ID) {
						t.Fatal("handoff did not complete")
					}
				})
			})
		}
	}
}

func TestHandoffResourcesT86a(t *testing.T) {
	for _, tc := range []struct {
		before, after, extra domain.Bytes
		ok                   bool
	}{
		{24, 48, 16, true}, {24, 48, 32, false}, {48, 24, 16, true}, {48, 24, 32, false},
	} {
		t.Run(fmt.Sprintf("%d-%d-%d", tc.before, tc.after, tc.extra), func(t *testing.T) {
			s, f, a := training(t, tc.before)
			b := handoffJob(t, s, f, "image", 16, tc.after, 10)
			round(t, s, f)
			start(t, s, a, a.Latest().Stop())
			l := handoffJob(t, s, f, "inference", 4, tc.extra, 15)
			p, err := s.Preview(f)
			if err != nil {
				t.Fatal(err)
			}
			if tc.ok && p.Nodes["n"].Peak.RAM != 64*domain.GiB {
				t.Fatal("wrong projected peak", p)
			}
			round(t, s, f)
			if (l.Latest() != nil) != tc.ok || b.Latest() != nil || len(a.Latest().Stops) != 1 {
				t.Fatal(tc, p)
			}
			if !tc.ok && !strings.Contains(p.Waiting[l.ID], "RAM") {
				t.Fatal("no reason for wait", p)
			}
		})
	}
}

func TestHandoffCumulativeT86a(t *testing.T) {
	s, f, a := training(t, 24)
	handoffJob(t, s, f, "image", 16, 48, 10)
	round(t, s, f)
	start(t, s, a, a.Latest().Stop())
	x := handoffJob(t, s, f, "small1", 1, 8, 1)
	y := handoffJob(t, s, f, "small2", 1, 8, 1)
	z := handoffJob(t, s, f, "small3", 1, 8, 1)
	round(t, s, f)
	if x.Latest() == nil || y.Latest() == nil || z.Latest() != nil {
		t.Fatal("lost cumulative RAM constraint")
	}
	s = reload(t, s)
	round(t, s, f)
	if s.Jobs[z.ID].Latest() != nil {
		t.Fatal("lost cumulative constraint at restart")
	}
	f["other"] = fixture("other", s.Jobs[z.ID])
	round(t, s, f)
	if got := s.Jobs[z.ID].Latest(); got == nil || got.Node != "other" {
		t.Fatal("did not select the other host", got)
	}
}

func TestHandoffEligibilityT86a(t *testing.T) {
	for _, mode := range []string{"exclusive receiver", "exclusive candidate", "no sharing", "measured", "legacy", "strict", "when", "alternate card", "lost card"} {
		t.Run(mode, func(t *testing.T) {
			s, f, a := training(t, 24)
			b := handoffJob(t, s, f, "image", 16, 48, 10)
			n := f["n"]
			switch mode {
			case "exclusive receiver":
				b.Spec.Requires.Exclusive = domain.ExclusiveNode
			case "no sharing":
				n.Hardware.Concurrent = false
			case "measured":
				n.Hardware.Measured = map[string]scheduler.Usage{a.Latest().ID: {RAM: 50 * domain.GiB}}
				n.Hardware.External.RAM = 50 * domain.GiB
			case "alternate card", "lost card":
				// Use a third, idle card for the multi-card receiver.
				n.Hardware.GPUs = append(n.Hardware.GPUs, domain.GPU{UUID: "third", Name: "reserve", VRAM: 16 * domain.GiB})
				b.Spec.Requires.GPU.Count = 2
			}
			f["n"] = n
			round(t, s, f)
			if s.Handoffs["n"] == nil {
				t.Fatal("expected a handoff")
			}
			start(t, s, a, a.Latest().Stop())
			l := handoffJob(t, s, f, "inference", 4, 16, 1)
			switch mode {
			case "legacy":
				s.Handoffs["n"].Target = nil
			case "exclusive candidate":
				l.Spec.Requires.Exclusive = domain.ExclusiveNode
			case "strict":
				handoffJob(t, s, f, "head", 16, 56, 3)
			case "when":
				l.Spec.When = []string{a.ID + ":running"}
			case "alternate card":
				l.Spec.Requires.GPU.Cards = []string{"reserve"}
				if p, err := s.Preview(f); err != nil || !strings.Contains(p.Waiting[l.ID], "handoff target: GPU third") {
					t.Fatal("expected conflict specifically on the receiver's second GPU", err, p.Waiting)
				}
			case "lost card":
				n.Hardware.GPUs = n.Hardware.GPUs[:2]
				f["n"] = n
			}
			round(t, s, f)
			if l.Latest() != nil || b.Latest() != nil || len(a.Latest().Stops) != 1 {
				t.Fatal("bypassed constraint", l.Latest())
			}
		})
	}
}

func TestHandoffCPUSlotsT86a(t *testing.T) {
	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			s, f, a := training(t, 48)
			n := f["n"]
			n.Hardware.MaxCPUOnlyJobs = &limit
			f["n"] = n
			// A CPU-only job takes the RAM from training.
			b := handoffJob(t, s, f, "image", 0, 32, 10)
			round(t, s, f)
			start(t, s, a, a.Latest().Stop())
			c := handoffJob(t, s, f, "tokenize", 0, 16, 5)
			round(t, s, f)
			if (c.Latest() != nil) != (limit == 2) || b.Latest() != nil {
				t.Fatal("CPU-only commitment ignored", c.Latest())
			}
		})
	}
}

func finishInterruption(t *testing.T, j *Job) {
	t.Helper()
	a := j.Latest()
	confirm(t, j, a.Stop(), Exited, 0)
	confirm(t, j, &a.Main, Exited, 0)
	a.Released = true
}

func TestNestedMultiGPUHandoffT86a(t *testing.T) {
	s, a := newState(t)
	a.Spec.Requires.GPU = domain.GPURequest{Count: 2, VRAM: 4 * domain.GiB}
	f := twoCards(a)
	round(t, s, f)
	start(t, s, a, &a.Latest().Main)
	b := handoffJob(t, s, f, "second", 16, 1, 5)
	round(t, s, f)
	start(t, s, a, a.Latest().Stop())
	finishInterruption(t, a)
	round(t, s, f)
	start(t, s, b, &b.Latest().Main)
	c := handoffJob(t, s, f, "third", 16, 1, 10)
	round(t, s, f)
	start(t, s, b, b.Latest().Stop())
	l := handoffJob(t, s, f, "small", 4, 1, 12)
	round(t, s, f)
	if l.Latest() != nil || c.Latest() != nil || !slices.Equal(a.Allocation.WaitsFor, []string{b.ID}) || len(a.Attempts) != 1 {
		t.Fatal("borrowed the small card from an upstream recovery")
	}
	action(t, s, c, "cancel")
	action(t, s, l, "cancel")
	finishInterruption(t, b)
	round(t, s, f)
	if len(b.Attempts) != 2 || b.Latest().Main.Kind != "resume" || len(a.Attempts) != 1 {
		t.Fatal("lost strict recovery after cancellation")
	}
	start(t, s, b, &b.Latest().Main)
	confirm(t, b, &b.Latest().Main, Exited, 0)
	b.Latest().Released = true
	round(t, s, f)
	if len(a.Attempts) != 2 || !slices.Equal(a.Latest().GPUs, []string{"card", "small"}) {
		t.Fatal("lost both-card reservation")
	}
}

func TestPartialHandoffReloadT86b(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%t", cancel), func(t *testing.T) {
			s, a := newState(t)
			a.Spec.Requires.GPU.VRAM = 10 * domain.GiB
			f := twoCards(a)
			b := handoffJob(t, s, f, "b", 6, 8, 1)
			round(t, s, f)
			for _, j := range []*Job{a, b} {
				start(t, s, j, &j.Latest().Main)
			}
			c := handoffJob(t, s, f, "c", 16, 48, 10)
			round(t, s, f)
			for _, j := range []*Job{a, b} {
				start(t, s, j, j.Latest().Stop())
			}
			finishInterruption(t, a)
			stop := b.Latest().Stop().ID
			b.Latest().Uncertain = "detached"
			l := handoffJob(t, s, f, "small", 4, 16, 2)
			round(t, s, f)
			if l.Latest() == nil || a.Allocation == nil || len(a.Attempts) != 1 || c.Latest() != nil {
				t.Fatal("unsafe early release or independent task blocked")
			}
			start(t, s, l, &l.Latest().Main)
			independent := l.Latest().ID
			if cancel {
				action(t, s, c, "cancel")
			}
			s = reload(t, s)
			a, b, c, l = s.Jobs[a.ID], s.Jobs[b.ID], s.Jobs[c.ID], s.Jobs[l.ID]
			round(t, s, f)
			if a.Allocation == nil || len(a.Attempts) != 1 || b.Latest().Stop().ID != stop || len(b.Latest().Stops) != 1 || len(s.Handoffs) != 1 || len(l.Attempts) != 1 || l.Latest().ID != independent || c.Latest() != nil || b.Latest().InterruptWait() != "" {
				t.Fatal("replayed a grant or lost unknown resources")
			}
			finishInterruption(t, b)
			round(t, s, f)
			if len(l.Attempts) != 1 || l.Allocation.Attempt != independent || len(s.Handoffs) != 0 {
				t.Fatal("stale target overwritten")
			}
			if cancel {
				if len(a.Attempts) != 2 || len(b.Attempts) != 2 || c.Latest() != nil {
					t.Fatal("victims did not recover")
				}
			} else if len(a.Attempts) != 1 || len(b.Attempts) != 1 || len(c.Attempts) != 1 {
				t.Fatal("original handoff did not complete")
			}
		})
	}
}

// An independent job must not break the receiver's first-start condition
// by preempting its service elsewhere. It can still use a truly idle host.
func TestHandoffLiveDependencyT86a(t *testing.T) {
	s, f, a := training(t, 24)
	v := spec()
	v.Requires.Node.ID = "service"
	v.Requires.GPU.VRAM = 16 * domain.GiB
	server := enqueue(t, s, v, "service")
	f["service"] = fixture("service", server)
	round(t, s, f)
	start(t, s, server, &server.Latest().Main)
	b := handoffJob(t, s, f, "image", 16, 48, 10)
	b.Spec.When = []string{server.ID + ":running"}
	round(t, s, f)
	start(t, s, a, a.Latest().Stop())
	x := handoffJob(t, s, f, "other", 16, 8, 11)
	f["service"].Prepared[x.ID] = Preparation{Instance: "candidate"}
	round(t, s, f)
	if x.Latest() != nil || server.Latest().Stop() != nil || len(s.Handoffs) != 1 {
		t.Fatal("broke pending live dependency")
	}
	f["spare"] = fixture("spare", x, b)
	round(t, s, f)
	if x.Latest() == nil || x.Latest().Node != "spare" || b.Latest() != nil || len(s.Handoffs) != 1 {
		t.Fatal("wrong receiver or alternate assignment")
	}
}

func TestHandoffAutoTransferT86(t *testing.T) {
	s, f, a := training(t, 24)
	b := handoffJob(t, s, f, "image", 16, 48, 10)
	round(t, s, f)
	start(t, s, a, a.Latest().Stop())
	v := spec()
	v.Requires.Node.ID = "n"
	v.Requires.Packages = map[string]domain.PackageRequirement{"data": {Name: "datasets/train", Version: "1.4.0"}}
	v.AutoTransfer = true
	enqueue(t, s, v, "fetch")
	f["source"] = fixture("source")
	if err := s.Catalog.Register("source", "datasets/train@1.4.0", strings.Repeat("a", 64), 1024, Replica{Origin: "link"}); err != nil {
		t.Fatal(err)
	}
	round(t, s, f)
	if len(s.Catalog.Transfers) != 0 {
		t.Fatal("handoff opened a new transfer")
	}
	action(t, s, b, "cancel")
	confirm(t, a, a.Latest().Stop(), Exited, 1)
	round(t, s, f)
	if len(s.Handoffs) != 0 || !a.Latest().StopFailed || a.Allocation == nil || len(s.Catalog.Transfers) != 1 {
		t.Fatal("expected transfer only after settled handoff and free small card")
	}
}

func TestHandoffStopFailureT86b(t *testing.T) {
	s, f, a := training(t, 24)
	b := handoffJob(t, s, f, "image", 16, 48, 10)
	l := handoffJob(t, s, f, "small", 4, 16, 1)
	round(t, s, f)
	start(t, s, l, &l.Latest().Main)
	start(t, s, a, a.Latest().Stop())
	confirm(t, a, a.Latest().Stop(), Exited, 1)
	round(t, s, f)
	if len(a.Latest().Stops) != 1 || len(s.Handoffs) != 0 || a.Allocation == nil || a.Status() != "running" || b.Latest() != nil || len(l.Attempts) != 1 {
		t.Fatal("failed stop disturbed independent work or released training")
	}
}

func TestHandoffRecheckReceiverT86b(t *testing.T) {
	for _, result := range []string{"ready", "cancel", "failed"} {
		t.Run(result, func(t *testing.T) {
			s, f, a := training(t, 24)
			b := handoffJob(t, s, f, "image", 16, 48, 10)
			round(t, s, f)
			start(t, s, a, a.Latest().Stop())
			s = reload(t, s)
			a, b = s.Jobs[a.ID], s.Jobs[b.ID]
			delete(f["n"].Prepared, b.ID)
			if got := s.PreparationOrder("n", f); !slices.Equal(got, []string{b.ID}) {
				t.Fatal("failed to recheck the receiver", got)
			}
			f["n"].Prepared[b.ID] = Preparation{Problem: Preparing}
			finishInterruption(t, a)
			round(t, s, f)
			if len(a.Attempts) != 1 || b.Latest() != nil || s.Handoffs["n"] == nil {
				t.Fatal("started before recheck")
			}
			switch result {
			case "ready":
				f["n"].Prepared[b.ID] = Preparation{Instance: "image"}
			case "cancel":
				action(t, s, b, "cancel")
			case "failed":
				f["n"].Prepared[b.ID] = Preparation{Problem: "invalid environment", Failed: true}
			}
			round(t, s, f)
			if len(s.Handoffs) != 0 || result == "ready" && (len(a.Attempts) != 1 || b.Latest() == nil) || result != "ready" && (len(a.Attempts) != 2 || b.Latest() != nil) {
				t.Fatal("wrong recheck resolution")
			}
		})
	}
}
