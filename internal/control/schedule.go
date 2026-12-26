package control

import (
	"fmt"
	"maps"
	"slices"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

// Facts are published with an expiring lease. The executor can only pick up
// fresh grants bearing its current process identity.
type Facts struct {
	SampledAt int64 `json:"sampled_at"`
	Session  string                 `json:"session"`
	Hardware scheduler.Node         `json:"hardware"`
	Prepared map[string]Preparation `json:"prepared,omitempty"`
}

type Preparation struct {
	Instance string           `json:"instance,omitempty"`
	Inputs   map[string]Input `json:"inputs,omitempty"`
	Problem  string           `json:"problem,omitempty"`
	Failed   bool             `json:"failed,omitempty"`
}

type Fleet map[string]Facts

func (f Fleet) live(node string) bool {
	n, ok := f[node]
	return ok && n.Session != "" && n.Hardware.Unavailable == ""
}

type Handoff struct {
	Plan  []scheduler.Dispatch `json:"plan"`
	Stops map[string]string    `json:"stops"`
}

func (s *State) keys() []string { return slices.Sorted(maps.Keys(s.Jobs)) }

// withdraw removes a verified release without erasing indirect waits.
func (s *State) withdraw(j *Job) error {
	if j.Allocation == nil {
		return nil
	}
	node := j.Latest().Node
	current := scheduler.Allocations{}
	for id, p := range s.Jobs {
		if p.Allocation != nil && p.Latest().Node == node {
			current[id] = *p.Allocation
		}
	}
	next, err := current.Release(j.ID)
	if err != nil {
		return err
	}
	for id, a := range next {
		s.Jobs[id].Allocation.WaitsFor = a.WaitsFor
	}
	j.Allocation = nil
	return nil
}

func (s *State) settle() error {
	for _, id := range s.keys() {
		j := s.Jobs[id]
		a := j.Latest()
		if a == nil {
			continue
		}
		j.advance()
		j.reconcileIntent()
		if j.Allocation == nil || !a.Released {
			continue
		}
		if a.Interrupted == "preempt" && j.Intent != Pause && j.Result == "" {
			j.Allocation.Attempt = ""
			continue
		}
		if err := s.withdraw(j); err != nil {
			return err
		}
		if !j.Started {
			j.Inputs = nil
			j.Instance = ""
		}
	}
	return nil
}

// Build synthesizes a read-only scheduler input. Offline executions remain in
// the ledger. Unknown or unprepared jobs do not block an unrelated GPU.
func (s *State) Build(f Fleet) (scheduler.Snapshot, map[string]string) {
	var snap scheduler.Snapshot
	waiting := map[string]string{}
	busy := map[string]bool{}
	for _, h := range s.Handoffs {
		for _, d := range h.Plan {
			busy[d.Job] = true
		}
	}
	keys := s.keys()
	for _, id := range keys {
		j := s.Jobs[id]
		if j.Result != "" || j.Intent == Pause || j.Allocation != nil || busy[id] {
			continue
		}
		if j.Intent == Cancel && !j.Suspended() {
			continue
		}
		if why := s.WaitingFor(j, f.live); why != "" {
			waiting[id] = why
			continue
		}
		r := scheduler.Request{ID: id, Rank: j.Rank, Requires: j.Spec.Requires.Requirements, Prefers: j.Spec.Prefers,
			CanPreempt: domain.Enabled(j.Spec.CanPreempt), Unavailable: map[string]string{}}
		if j.Started {
			r.Requires.Node.ID = j.Latest().Node
		}
		for node, n := range f {
			p := n.Prepared[id]
			switch {
			case j.Rejected[node] != "":
				r.Unavailable[node] = j.Rejected[node]
			case p.Problem != "":
				r.Unavailable[node] = p.Problem
			case p.Instance == "":
				r.Unavailable[node] = "environment or inputs not ready"
			case j.Started && p.Instance != j.Instance:
				r.Unavailable[node] = "original instance unavailable"
			}
		}
		snap.Queue = append(snap.Queue, r)
	}
	for _, node := range slices.Sorted(maps.Keys(f)) {
		info := f[node]
		n := info.Hardware
		n.ID = node
		if len(n.GPUs) == 0 {
			continue
		}
		if s.Handoffs[node] != nil {
			n.Unavailable = "handoff in progress"
		}
		n.Allocations = scheduler.Allocations{}
		for _, id := range keys {
			j := s.Jobs[id]
			a := j.Latest()
			if j.Allocation == nil || a.Node != node {
				continue
			}
			claim := *j.Allocation
			claim.Rank = j.Rank
			suspended := a.Released && j.Suspended() && j.Intent != Pause
			ready := info.Prepared[id]
			if suspended {
				claim.Held = ready.Instance == "" || ready.Instance != j.Instance || ready.Problem != ""
			} else {
				claim.Held = j.Status() != "running" || a.StopFailed || j.Intent != Run
			}
			claim.CanYield = !claim.Held && domainCanYield(j)
			claim.CanPreempt = domain.Enabled(j.Spec.CanPreempt)
			n.Allocations[id] = claim
		}
		snap.Nodes = append(snap.Nodes, n)
	}
	return snap, waiting
}

func (s *State) Preview(f Fleet) (scheduler.Plan, error) {
	snap, waiting := s.Build(f)
	p, err := scheduler.Schedule(snap)
	if err != nil {
		return p, err
	}
	maps.Copy(p.Waiting, waiting)
	return p, nil
}

// valid rechecks every new wait, including indirect victims whose priority
// or protection could have changed since the handoff was planned.
func (s *State) valid(h *Handoff, f Fleet) bool {
	for _, d := range h.Plan {
		j := s.Jobs[d.Job]
		if j.Result != "" || j.Intent == Pause || s.WaitingFor(j, f.live) != "" || !f.live(d.Node) {
			return false
		}
		for _, id := range d.NewWaits {
			v := s.Jobs[id]
			if v.Result != "" || v.Intent != Run || v.StopFailed() || !domain.Enabled(j.Spec.CanPreempt) || !domainCanYield(v) || v.Priority >= j.Priority {
				return false
			}
		}
	}
	return true
}

func (j *Job) StopFailed() bool { return j.Latest() != nil && j.Latest().StopFailed }

func (s *State) reconcileHandoffs(f Fleet) {
	for node, h := range s.Handoffs {
		valid := s.valid(h, f)
		done := true
		for id, op := range h.Stops {
			a := s.Jobs[id].Latest()
			c := a.Stop()
			if c == nil || c.ID != op {
				continue
			}
			if !valid && c.Pending() {
				c.Phase = Sealed
				c.Detail = "preemption withdrawn"
			}
			if !c.Done() || c.OK() && !a.Released {
				done = false
			}
		}
		// Always replan after the actual interruption. Never publish the
		// speculative target over a newer graph or changed user intent.
		if done {
			delete(s.Handoffs, node)
		}
	}
}

// Reconcile is evaluated on a fresh replicated snapshot by the leader. All
// mutations, including grants and reservations, require a single fenced CAS.
func (s *State) Reconcile(f Fleet) error {
	if s.Handoffs == nil {
		s.Handoffs = map[string]*Handoff{}
	}
	s.reconcileHandoffs(f)
	if err := s.settle(); err != nil {
		return err
	}
	for _, id := range s.keys() {
		j := s.Jobs[id]
		a := j.Latest()
		if a == nil || a.Released {
			continue
		}
		for _, op := range a.Commands() {
			if op.Phase != Ready || op.Owner != f[a.Node].Session {
				continue
			}
			if op == &a.Main && s.WaitingFor(j, f.live) != "" {
				op.Phase, op.Detail = Sealed, "withdrawn before grant"
				continue
			}
			if err := s.Grant(j, op, f.live); err != nil {
				continue
			}
		}
	}
	p, err := s.Preview(f)
	if err != nil {
		return err
	}
	byNode := map[string][]scheduler.Dispatch{}
	for _, d := range p.Dispatches {
		byNode[d.Node] = append(byNode[d.Node], d)
	}
	for _, node := range slices.Sorted(maps.Keys(byNode)) {
		group := byNode[node]
		h := &Handoff{Plan: group, Stops: map[string]string{}}
		for _, d := range group {
			for id, attempt := range d.Interrupts {
				v := s.Jobs[id]
				if v.Latest().ID != attempt || v.Status() != "running" {
					return fmt.Errorf("invalid interrupt target %s", id)
				}
				v.interrupt("preempt")
				h.Stops[id] = v.Latest().Stop().ID
			}
		}
		if len(h.Stops) > 0 {
			s.Handoffs[node] = h
			continue
		}
		for id, claim := range p.Nodes[node].Target {
			s.Jobs[id].Allocation = &claim
		}
		for _, d := range group {
			j := s.Jobs[d.Job]
			prep := f[node].Prepared[d.Job]
			if !j.Started {
				j.Instance, j.Inputs = prep.Instance, prep.Inputs
			}
			a := j.assign(node, d.GPUs)
			j.Allocation.Attempt = a.ID
			j.Problem = ""
		}
	}
	return nil
}
