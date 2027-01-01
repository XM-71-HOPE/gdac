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
	Ephemeral   bool                     `json:"ephemeral,omitempty"`
	Progress    map[string]string        `json:"progress,omitempty"`
	DeclineAuto bool                     `json:"decline_auto,omitempty"`
	SampledAt   int64                    `json:"sampled_at"`
	Session     string                   `json:"session"`
	Hardware    scheduler.Node           `json:"hardware"`
	Runtimes    map[string]RuntimeStatus `json:"runtimes,omitempty"`
	Prepared    map[string]Preparation   `json:"prepared,omitempty"`
}

type Preparation struct {
	Generation uint64           `json:"generation,omitempty"`
	Runtime    string           `json:"runtime,omitempty"`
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
	set, err := s.GPUSet(j)
	if err != nil {
		return nil, err
	}
	if err := n.MatchesPlacement(j.placementRequirements(), set); err != nil {
		return nil, err
	}
	inputs, _, err := s.Catalog.Resolve(j, n.ID, false, nil)
	return inputs, err
}

func (s *State) prepared(j *Job, node string, info Facts) string {
	p := info.Prepared[j.ID]
	// Recheck even a cached instance, including preempted recoveries
	// which enter the scheduler through the allocation ledger.
	if j.Spec.Requires.GPU.SameAs != "" {
		info.Hardware.ID = node
		set, err := s.GPUSet(j)
		if err != nil {
			return err.Error()
		}
		r, err := scheduler.WithVendor(j.placementRequirements(), p.Vendor)
		if err != nil {
			return err.Error()
		}
		if err := info.Hardware.MatchesPlacement(r, set); err != nil {
			return err.Error()
		}
	}
	if why := s.runtimeProblem(j, node, info); why != "" {
		return why
	}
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
	if !j.Started && j.Spec.Environment.Package != "" && info.Runtimes != nil && p.Runtime == "" {
		return "waiting for resolved environment runtime"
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
	// Target preserves the complete recovery graph, including the extra
	// resources needed by the receivers. Never commit it as a live graph.
	Target scheduler.Allocations `json:"target,omitempty"`
	Plan   []scheduler.Dispatch  `json:"plan"`
	Stops  map[string]string     `json:"stops"`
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
	keep := map[string]bool{}
	for _, h := range s.Handoffs {
		for _, d := range h.Plan {
			busy[d.Job] = true
			j := s.Jobs[d.Job]
			if j.Result != "" || j.Intent == Pause {
				continue
			}
			waiting[d.Job] = "waiting for handoff on " + d.Node
			if !j.Started {
				for _, rule := range j.Spec.When {
					id, _ := domain.Dependency(rule)
					keep[id] = true
				}
			}
		}
	}
	keys := s.keys()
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
		if j.Result != "" || j.Intent == Pause || busy[id] {
			continue
		}
		if j.Intent == Cancel && !j.Suspended() {
			continue
		}
		if j.Allocation != nil && (j.Spec.Requires.GPU.SameAs == "" || !j.Suspended() && !j.Latest().Main.Pending()) {
			continue
		}
		set, err := s.GPUSet(j)
		if err != nil {
			waiting[id] = err.Error()
			continue
		}
		// A missing device can also suppress the node's entire ledger.
		// Preserve the specific reason even when no scheduler node remains.
		if set != nil {
			n := f[set.Node].Hardware
			n.ID = set.Node
			if !f.Live(set.Node) || len(n.GPUs) == 0 {
				waiting[id] = fmt.Sprintf("same_as requires unavailable node %q", set.Node)
				continue
			}
			if err := n.MatchesPlacement(j.placementRequirements(), set); err != nil {
				waiting[id] = err.Error()
				continue
			}
		}
		if j.Allocation != nil {
			continue
		}
		if why := s.WaitingFor(j, f.Live); why != "" {
			waiting[id] = why
			continue
		}
		r := scheduler.Request{ID: id, Rank: j.Rank, Requires: j.placementRequirements(), GPUSet: set, Prefers: j.Spec.Prefers,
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
		h := s.Handoffs[node]
		if h != nil && len(h.Target) == 0 {
			// A pre-upgrade handoff has no durable target graph.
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
			if h != nil && (busy[id] || h.Stops[id] != "") {
				claim.Held = true
			}
			claim.CanYield = !claim.Held && domainCanYield(j)
			claim.CanPreempt = domain.Enabled(j.Spec.CanPreempt)
			n.Allocations[id] = claim
		}
		if !lostCard {
			if h != nil && len(h.Target) > 0 {
				if snap.Handoffs == nil {
					snap.Handoffs = map[string]scheduler.Allocations{}
				}
				snap.Handoffs[node] = h.projection(n.Allocations)
			}
			snap.Nodes = append(snap.Nodes, n)
		}
	}
	return snap, waiting
}

// projection updates the constraint for independent starts and verified
// withdrawals since the original decision. Preserve both sides of every
// planned wait; only continuing attempts contribute live samples there.
func (h *Handoff) projection(current scheduler.Allocations) scheduler.Allocations {
	target := maps.Clone(h.Target)
	receivers := map[string]bool{}
	for _, d := range h.Plan {
		if _, ok := target[d.Job]; !ok {
			return nil
		}
		receivers[d.Job] = true
	}
	for _, id := range slices.Sorted(maps.Keys(target)) {
		if _, ok := current[id]; !ok && !receivers[id] {
			target, _ = target.Release(id)
		}
	}
	for id, live := range current {
		saved, ok := target[id]
		if !ok {
			target[id] = live
			continue
		}
		if len(saved.WaitsFor) == 0 {
			saved.Attempt = live.Attempt
			target[id] = saved
		}
	}
	return target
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

// checkHandoff rechecks every new wait, including indirect victims whose priority
// or protection could have changed since the handoff was planned.
// Rechecking is only true for a reported in-progress preparation. It
// cannot authorize new stops or turn an absent report into a reservation.
func (s *State) checkHandoff(h *Handoff, f Fleet) (ready, rechecking bool) {
	for _, d := range h.Plan {
		j := s.Jobs[d.Job]
		if j.Result != "" || j.Intent == Pause || s.WaitingFor(j, f.Live) != "" || !f.Live(d.Node) {
			return false, false
		}
		if why := s.prepared(j, d.Node, f[d.Node]); why != "" {
			p := f[d.Node].Prepared[d.Job]
			if why != Preparing || p.Generation != j.Generation || p.Failed || j.Rejected[d.Node] != "" {
				return false, false
			}
			rechecking = true
		}
		for _, id := range d.NewWaits {
			v := s.Jobs[id]
			if v.Result != "" || v.Intent != Run || v.StopFailed() || !domain.Enabled(j.Spec.CanPreempt) || !domainCanYield(v) || v.Priority >= j.Priority {
				return false, false
			}
		}
	}
	return !rechecking, rechecking
}

func (j *Job) StopFailed() bool { return j.Latest() != nil && j.Latest().StopFailed }

func (s *State) reconcileHandoffs(f Fleet) {
	for node, h := range s.Handoffs {
		ready, rechecking := s.checkHandoff(h, f)
		done := true
		for id, op := range h.Stops {
			a := s.Jobs[id].Latest()
			c := a.Stop()
			if c == nil || c.ID != op {
				rechecking = false
				continue
			}
			if !ready && c.Pending() {
				c.Phase = Sealed
				c.Detail = "preemption withdrawn"
			}
			if c.Done() && !c.OK() {
				rechecking = false
			}
			if !c.Done() || (c.OK() || a.Uncertain != "") && !a.Settled() {
				done = false
			}
		}
		// Always replan after the actual interruption. Never publish the
		// speculative target over a newer graph or changed user intent.
		if done && !rechecking {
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
		// A fresh probe can withdraw a planned start or resume. Only the
		// executor can settle a grant, and hooks for live attempts still run.
		if a.Main.Pending() && a.Uncertain == "" && f.Live(a.Node) && f[a.Node].RuntimeProblem(j) != "" {
			a.Main.Phase, a.Main.Detail = Sealed, runtimeWithdrawn
			j.Revision++
			j.advance()
		}
		for _, op := range a.Commands() {
			if op.Phase != Ready || op.Owner != f[a.Node].Session {
				continue
			}
			if op == &a.Main && s.WaitingFor(j, f.Live) != "" {
				op.Phase, op.Detail = Sealed, "withdrawn before grant"
				continue
			}
			if op == &a.Main && j.Spec.Requires.GPU.SameAs != "" {
				n := f[a.Node].Hardware
				n.ID = a.Node
				assigned := &scheduler.GPUSet{Node: a.Node, UUIDs: a.GPUs}
				if n.MatchesPlacement(j.placementRequirements(), assigned) != nil {
					continue
				}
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
	revisit := map[string]string{}
	for _, node := range slices.Sorted(maps.Keys(byNode)) {
		group := byNode[node]
		h := &Handoff{Stops: map[string]string{}}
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
			if s.Handoffs[node] != nil {
				return fmt.Errorf("overlapping handoffs on %s", node)
			}
			h.Target = maps.Clone(p.Nodes[node].Target)
			for _, d := range group {
				// A direct start has no edges. An independent recovery
				// already has a claim and must keep it in both ledgers.
				if len(d.NewWaits) > 0 || len(d.Interrupts) > 0 ||
					d.Resume && len(s.Jobs[d.Job].Allocation.WaitsFor) > 0 {
					h.Plan = append(h.Plan, d)
					continue
				}
				if !d.Resume {
					delete(h.Target, d.Job)
				}
				revisit[d.Job] = node
			}
			s.Handoffs[node] = h
			continue
		}
		// An independent dispatch cannot modify anyone else's claim.
		// Outside an active handoff, publish the chosen recovery graph.
		if s.Handoffs[node] == nil {
			for id, claim := range p.Nodes[node].Target {
				if s.Jobs[id].Allocation != nil {
					s.Jobs[id].Allocation = &claim
				}
			}
		}
		for _, d := range group {
			s.assignDispatch(f, d, p.Nodes[node].Target[d.Job])
		}
	}
	if len(revisit) > 0 {
		// Reuse normal placement, including queue guards, in this same
		// transaction. Never create another preemption or transfer here.
		direct, err := s.Preview(f)
		if err != nil {
			return err
		}
		for _, d := range direct.Dispatches {
			if revisit[d.Job] == d.Node && len(d.NewWaits) == 0 && len(d.Interrupts) == 0 {
				s.assignDispatch(f, d, direct.Nodes[d.Node].Target[d.Job])
			}
		}
	}
	return nil
}

func (s *State) assignDispatch(f Fleet, d scheduler.Dispatch, claim scheduler.Allocation) {
	j := s.Jobs[d.Job]
	prep := f[d.Node].Prepared[d.Job]
	if !j.Started {
		j.Instance, j.Inputs = prep.Instance, prep.Inputs
	}
	resolved := f[d.Node].runtimeName(j)
	a := j.assign(d.Node, d.GPUs)
	if j.Spec.Environment.Package != "" {
		a.Runtime = resolved
	}
	claim.Attempt = a.ID
	j.Allocation = &claim
	j.Problem = ""
}
