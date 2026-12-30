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
	// Derived from membership and presence by the voter, never supplied by a peer.
	TransferUnavailable bool        `json:"-"`
	StorageOps          bool        `json:"storage_ops,omitempty"`
	Policy              *NodePolicy `json:"node_policy,omitempty"`
	// Non-voters (workers and entries) cannot protect a last managed copy.
	Ephemeral   bool                   `json:"ephemeral,omitempty"`
	Progress    map[string]string      `json:"progress,omitempty"`
	DeclineAuto bool                   `json:"decline_auto,omitempty"`
	SampledAt   int64                  `json:"sampled_at"`
	Session     string                 `json:"session"`
	Hardware    scheduler.Node         `json:"hardware"`
	Prepared    map[string]Preparation `json:"prepared,omitempty"`
}

type Preparation struct {
	Generation uint64           `json:"generation,omitempty"`
	Vendor     string           `json:"gpu_vendor,omitempty"`
	Instance   string           `json:"instance,omitempty"`
	Inputs     map[string]Input `json:"inputs,omitempty"`
	Problem    string           `json:"problem,omitempty"`
	Failed     bool             `json:"failed,omitempty"`
}

func (j *Job) placementRequirements() domain.Requirements {
	r := j.Spec.Requires.Requirements
	if j.Started {
		r.Node.ID = j.Latest().Node
	}
	return r
}

// CheckNode explains static eligibility from the snapshot alone. It doesn't
// check contention, prepare an environment or initiate a transfer.
func (s *State) CheckNode(j *Job, n scheduler.Node) (map[string]Input, error) {
	if err := n.MatchesIdle(j.placementRequirements()); err != nil {
		return nil, err
	}
	inputs, _, err := s.Catalog.Resolve(j, n.ID, false, nil)
	return inputs, err
}

func (s *State) prepared(j *Job, node string, info Facts) string {
	p := info.Prepared[j.ID]
	stale := !j.Started && p.Generation != j.Generation
	if !stale && p.Problem != "" {
		return p.Problem
	}
	if stale || p.Instance == "" {
		// Ineligible nodes skip preparation. Workers also never receive a
		// candidate with missing inputs. Explain that absence on the voter.
		info.Hardware.ID = node
		if _, err := s.CheckNode(j, info.Hardware); err != nil {
			return err.Error()
		}
		if stale {
			return "waiting for a new preparation"
		}
		return "waiting for preparation report"
	}
	if j.Started && j.Instance != p.Instance {
		return "original instance unavailable"
	}
	if len(j.Requirements()) > 0 {
		current, _, err := s.Catalog.Resolve(j, node, false, nil)
		if err != nil {
			return err.Error()
		}
		if !maps.Equal(p.Inputs, current) {
			return "input selection changed"
		}
	}
	return ""
}

type Fleet map[string]Facts

func (f Fleet) Live(node string) bool {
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
	keep := map[string]bool{}
	for _, j := range s.Jobs {
		if a := j.Latest(); j.Result == "" && !j.Started && a != nil && a.Main.Pending() {
			for _, rule := range j.Spec.When {
				id, _ := domain.Dependency(rule)
				keep[id] = true
			}
		}
	}
	for _, id := range keys {
		j := s.Jobs[id]
		if j.Result != "" || j.Intent == Pause || j.Allocation != nil || busy[id] {
			continue
		}
		if j.Intent == Cancel && !j.Suspended() {
			continue
		}
		if why := s.WaitingFor(j, f.Live); why != "" {
			waiting[id] = why
			continue
		}
		r := scheduler.Request{ID: id, Rank: j.Rank, Requires: j.placementRequirements(), Prefers: j.Spec.Prefers,
			CanPreempt: domain.Enabled(j.Spec.CanPreempt), Unavailable: map[string]string{}}
		if !j.Started {
			for _, rule := range j.Spec.When {
				upstream, _ := domain.Dependency(rule)
				r.KeepRunning = append(r.KeepRunning, upstream)
			}
		}
		r.VendorByNode = map[string]string{}
		for node, n := range f {
			if p := n.Prepared[id]; j.Started || p.Generation == j.Generation {
				r.VendorByNode[node] = p.Vendor
			}
			if j.Rejected[node] != "" {
				r.Unavailable[node] = j.Rejected[node]
			} else if why := s.prepared(j, node, n); why != "" {
				r.Unavailable[node] = why
			}
		}
		snap.Queue = append(snap.Queue, r)
	}
	for _, node := range slices.Sorted(maps.Keys(f)) {
		info := f[node]
		n := info.Hardware
		n.ID = node
		if len(n.GPUs) == 0 || n.Unavailable != "" {
			// Incomplete hardware must not invalidate other nodes' plans.
			// The original claim stays in the durable job record.
			continue
		}
		if s.Handoffs[node] != nil {
			n.Unavailable = "handoff in progress"
		}
		n.Allocations = scheduler.Allocations{}
		lostCard := false
		for _, id := range keys {
			j := s.Jobs[id]
			a := j.Latest()
			if j.Allocation == nil || a.Node != node {
				continue
			}
			claim := *j.Allocation
			for gpu := range claim.VRAM {
				if !slices.ContainsFunc(n.GPUs, func(c domain.GPU) bool { return c.UUID == gpu }) {
					lostCard = true
				}
			}
			claim.Rank = j.Rank
			suspended := a.Released && j.Suspended() && j.Intent != Pause
			if suspended {
				why := s.prepared(j, node, info)
				claim.Held = why != ""
				if claim.Held {
					waiting[id] = node + ": " + why
				}
			} else {
				claim.Held = keep[id] || j.Status() != "running" || a.StopFailed || j.Intent != Run
			}
			claim.CanYield = !claim.Held && domainCanYield(j)
			claim.CanPreempt = domain.Enabled(j.Spec.CanPreempt)
			n.Allocations[id] = claim
		}
		if !lostCard {
			snap.Nodes = append(snap.Nodes, n)
		}
	}
	return snap, waiting
}

func (s *State) Snapshot(f Fleet) scheduler.Snapshot {
	snap, waiting := s.Build(f)
	if snap.Nodes == nil {
		snap.Nodes = []scheduler.Node{}
	}
	snap.Waiting = waiting
	return snap
}
func (s *State) Preview(f Fleet) (scheduler.Plan, error) { return scheduler.Schedule(s.Snapshot(f)) }

// valid rechecks every new wait, including indirect victims whose priority
// or protection could have changed since the handoff was planned.
func (s *State) valid(h *Handoff, f Fleet) bool {
	for _, d := range h.Plan {
		j := s.Jobs[d.Job]
		if j.Result != "" || j.Intent == Pause || s.WaitingFor(j, f.Live) != "" || !f.Live(d.Node) || s.prepared(j, d.Node, f[d.Node]) != "" {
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
	for _, node := range slices.Sorted(maps.Keys(f)) {
		for id, p := range f[node].Prepared {
			j := s.Jobs[id]
			if j == nil || !p.Failed || p.Generation != j.Generation || j.Started || j.Result != "" || j.Allocation != nil {
				continue
			}
			if j.Rejected == nil {
				j.Rejected = map[string]string{}
			}
			j.Rejected[node] = p.Problem
			j.Problem = "preparation failed on " + node + ": " + p.Problem
		}
	}
	s.reconcileHandoffs(f)
	if err := s.settle(); err != nil {
		return err
	}
	for _, id := range s.keys() {
		j := s.Jobs[id]
		a := j.Latest()
		if a == nil || a.Settled() {
			continue
		}
		for _, op := range a.Commands() {
			if op.Phase != Ready || op.Owner != f[a.Node].Session {
				continue
			}
			if op == &a.Main && s.WaitingFor(j, f.Live) != "" {
				op.Phase, op.Detail = Sealed, "withdrawn before grant"
				continue
			}
			if err := s.Grant(j, op, f.Live); err != nil {
				continue
			}
		}
	}
	p, err := s.Preview(f)
	if err != nil {
		return err
	}
	s.autoTransfers(f, p)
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
