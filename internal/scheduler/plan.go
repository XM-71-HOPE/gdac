package scheduler

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gdac/internal/domain"
)

// Request is a runnable candidate. Its caller resolves intent, dependencies,
// package availability and the two preemption policy switches before planning.
type Request struct {
	// Preserve a first-start condition until the leader can check it at
	// grant time. This is not a lifetime dependency.
	KeepRunning  []string          `json:"keep_running,omitempty"`
	VendorByNode map[string]string `json:"vendor_by_node,omitempty"`
	ID           string            `json:"id"`
	domain.Rank
	Requires    domain.Requirements `json:"requires"`
	GPUSet      *GPUSet             `json:"gpu_set,omitempty"`
	Prefers     domain.Preference   `json:"prefers,omitempty"`
	CanPreempt  bool                `json:"can_preempt"`
	Unavailable map[string]string   `json:"unavailable,omitempty"` // node -> reason
}

type Snapshot struct {
	// Alternate, post-interruption ledgers for nodes with unfinished stops.
	// These are admission constraints, never execution grants.
	Handoffs map[string]Allocations `json:"handoffs,omitempty"`
	Waiting  map[string]string      `json:"waiting,omitempty"` // jobs blocked before placement
	Nodes    []Node                 `json:"nodes"`
	Queue    []Request              `json:"queue"`
}

type Dispatch struct {
	Job    string   `json:"job"`
	Node   string   `json:"node"`
	GPUs   []string `json:"gpus"`
	Resume bool     `json:"resume,omitempty"`
	// Includes indirect waits. Only Interrupts needs actual signaling.
	NewWaits   []string          `json:"new_waits,omitempty"`
	Interrupts map[string]string `json:"interrupts,omitempty"` // job -> attempt
}

type NodePlan struct {
	Target  Allocations `json:"target"`
	Peak    Usage       `json:"peak"`
	Blocked string      `json:"blocked,omitempty"`
}

type Plan struct {
	Dispatches []Dispatch          `json:"dispatches"`
	Waiting    map[string]string   `json:"waiting"`
	Nodes      map[string]NodePlan `json:"nodes"`
}

type workingNode struct {
	Node
	target  Allocations
	future  Allocations
	blocked string
	guard   *guard
	resumes map[string]Dispatch
}

// A strict queue protects only cards the waiting job can use. limit accounts
// for later admissions that would still occupy RAM after the busy card returns.
type guard struct {
	cards map[string]bool
	limit domain.Bytes
	whole bool
	cpu   bool
}

func (w *workingNode) protect(req Request, cards []string) {
	if w.Backfill {
		return
	}
	if w.guard == nil {
		w.guard = &guard{cards: map[string]bool{}, limit: w.RAM}
	}
	g := w.guard
	g.cpu = g.cpu || req.Requires.GPU.IsZero()
	g.whole = g.whole || !w.Concurrent || req.Requires.Scope() == domain.ExclusiveNode
	g.limit = min(g.limit, w.RAM-req.Requires.RAM)
	for _, id := range cards {
		g.cards[id] = true
	}
}

func (g *guard) check(a Allocation) string {
	if g == nil {
		return ""
	}
	if g.whole || a.Exclusive == domain.ExclusiveNode {
		return "strict queue protects the node"
	}
	if a.RAM > g.limit {
		return "strict queue protects host RAM"
	}
	for id := range a.VRAM {
		if g.cards[id] {
			return "strict queue protects a requested GPU"
		}
	}
	return ""
}

// Every live claim must retain its full physical footprint in the projection.
// An interrupted victim can lose its attempt there, but never its budget.
func preservesClaims(live, future Allocations) bool {
	for id, a := range live {
		b, ok := future[id]
		if !ok || a.RAM != b.RAM || a.Exclusive != b.Exclusive || !maps.Equal(a.VRAM, b.VRAM) ||
			b.Attempt != "" && b.Attempt != a.Attempt {
			return false
		}
	}
	return true
}

func prepare(s Snapshot) ([]*workingNode, []Request, error) {
	nodes := slices.Clone(s.Nodes)
	slices.SortFunc(nodes, func(x, y Node) int { return cmp.Compare(x.ID, y.ID) })
	seen := map[string]bool{}
	var work []*workingNode
	for i, n := range nodes {
		if i > 0 && nodes[i-1].ID == n.ID {
			return nil, nil, fmt.Errorf("duplicate node ID %q", n.ID)
		}
		n.GPUs = slices.Clone(n.GPUs)
		slices.SortFunc(n.GPUs, func(x, y domain.GPU) int { return cmp.Compare(x.UUID, y.UUID) })
		if err := n.validate(); err != nil {
			return nil, nil, err
		}
		for id := range n.Allocations {
			if seen[id] {
				return nil, nil, fmt.Errorf("multiple allocations for job %q", id)
			}
			seen[id] = true
		}
		if err := n.normalize(); err != nil {
			return nil, nil, err
		}
		w := &workingNode{Node: n, target: maps.Clone(n.Allocations), blocked: n.Unavailable, resumes: map[string]Dispatch{}}
		if w.target == nil {
			w.target = Allocations{}
		}
		if _, err := n.measure(w.target); err != nil && w.blocked == "" {
			w.blocked = err.Error()
		}
		if future, ok := s.Handoffs[n.ID]; ok {
			for _, id := range slices.Sorted(maps.Keys(future)) {
				if _, live := n.Allocations[id]; !live {
					if seen[id] {
						return nil, nil, fmt.Errorf("multiple allocations for job %q", id)
					}
					seen[id] = true
				}
			}
			w.future = maps.Clone(future)
			projected := n
			projected.Allocations = future
			// External usage was normalized once against the live attempts.
			// Never subtract a victim's sample again for the projection.
			if len(future) == 0 || !preservesClaims(n.Allocations, future) || projected.validate() != nil {
				w.blocked = "handoff commitments unavailable"
			} else if _, err := n.measure(future); err != nil {
				w.blocked = "handoff target: " + err.Error()
			}
		}
		work = append(work, w)
	}
	queue := slices.Clone(s.Queue)
	for _, r := range queue {
		if r.ID == "" || seen[r.ID] {
			return nil, nil, fmt.Errorf("missing or duplicate job ID %q", r.ID)
		}
		seen[r.ID] = true
		if err := r.Requires.Validate(); err != nil {
			return nil, nil, fmt.Errorf("job %s: %w", r.ID, err)
		}
	}
	slices.SortFunc(queue, func(x, y Request) int { return cmp.Or(x.Rank.Compare(y.Rank), cmp.Compare(x.ID, y.ID)) })
	return work, queue, nil
}

func (w *workingNode) recoveryOrder() []string {
	var order []string
	for id, a := range w.Allocations {
		if a.Attempt == "" {
			order = append(order, id)
		}
	}
	slices.SortFunc(order, func(x, y string) int {
		return cmp.Or(w.Allocations[x].Rank.Compare(w.Allocations[y].Rank), cmp.Compare(x, y))
	})
	return order
}

func (w *workingNode) reserveRecoveries(p *Plan) {
	for _, id := range w.recoveryOrder() {
		a := w.target[id]
		// The incumbent graph stays intact until all outstanding stops
		// reconcile. Only an already independent sink can resume in place.
		if w.future != nil && (len(a.WaitsFor) > 0 || len(w.future[id].WaitsFor) > 0) {
			p.Waiting[id] = "waiting for handoff"
			continue
		}
		switch {
		case w.blocked != "":
			p.Waiting[id] = w.blocked
			continue
		case a.Held:
			if p.Waiting[id] == "" {
				p.Waiting[id] = "recovery not ready"
			}
			continue
		}
		// Releasing only some outgoing edges cannot qualify a job to run.
		a.WaitsFor = nil
		base := maps.Clone(w.target)
		delete(base, id)
		c, reason := w.choose(base, id, a, a.CanPreempt && w.future == nil, 0)
		if c == nil {
			p.Waiting[id] = reason
			continue
		}
		w.target = c.target
		// A reversal has already selected a handoff, unlike a passive
		// recovery. Re-lending this sink could discard the only dispatch
		// carrying the interrupt for its still-running victim.
		if len(c.dispatch.NewWaits) != 0 {
			a.Held = true
			w.target[id] = a
		}
		c.dispatch.Resume = true
		w.resumes[id] = c.dispatch
	}
}

// Schedule constructs a complete target graph. Dispatches can only run after
// the executor has reconciled the handoff and obtained fresh authorization.
func Schedule(s Snapshot) (Plan, error) {
	work, queue, err := prepare(s)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Dispatches: []Dispatch{}, Waiting: map[string]string{}, Nodes: map[string]NodePlan{}}
	maps.Copy(p.Waiting, s.Waiting)
	for _, w := range work {
		w.reserveRecoveries(&p)
	}
	displaced := map[string]bool{}
	for _, r := range queue {
		if i := slices.IndexFunc(r.KeepRunning, func(id string) bool { return displaced[id] }); i >= 0 {
			p.Waiting[r.ID] = "waiting for " + r.KeepRunning[i] + ":running"
			continue
		}
		var best *choice
		var reasons []string
		eligible := map[*workingNode][]string{}
		for _, w := range work {
			c, ids, reason := w.place(r)
			if better(c, best) {
				best = c
			}
			if ids != nil {
				eligible[w] = ids
			}
			if reason != "" {
				reasons = append(reasons, w.ID+": "+reason)
			}
		}
		if best == nil {
			if len(reasons) == 0 {
				reasons = append(reasons, "no compute nodes")
			}
			p.Waiting[r.ID] = strings.Join(reasons, "; ")
			for w, ids := range eligible {
				w.protect(r, ids)
			}
			continue
		}
		w := best.node
		w.target = best.target
		if w.future != nil {
			w.future[r.ID] = w.target[r.ID]
		}
		for id := range best.dispatch.Interrupts {
			displaced[id] = true
		}
		for _, id := range r.KeepRunning {
			for _, host := range work {
				if a, ok := host.target[id]; ok {
					a.Held = true
					host.target[id] = a
				}
			}
		}
		if w.guard != nil {
			w.guard.limit -= r.Requires.RAM
		}
		p.Dispatches = append(p.Dispatches, best.dispatch)
	}
	for _, w := range work {
		for _, id := range w.recoveryOrder() {
			if len(w.target[id].WaitsFor) > 0 {
				p.Waiting[id] = "waiting for " + strings.Join(w.target[id].WaitsFor, ", ")
			} else if d, ok := w.resumes[id]; ok {
				p.Dispatches = append(p.Dispatches, d)
			}
		}
		peak, err := w.measure(w.target)
		if err != nil && w.blocked == "" {
			return Plan{}, fmt.Errorf("infeasible plan for %s: %w", w.ID, err)
		}
		if w.future != nil && w.blocked == "" {
			projected, err := w.measure(w.future)
			if err != nil {
				return Plan{}, fmt.Errorf("infeasible handoff for %s: %w", w.ID, err)
			}
			peak.RAM = max(peak.RAM, projected.RAM)
			peak.CPUOnly = max(peak.CPUOnly, projected.CPUOnly)
			for id, amount := range projected.VRAM {
				peak.VRAM[id] = max(peak.VRAM[id], amount)
			}
		}
		p.Nodes[w.ID] = NodePlan{w.target, peak, w.blocked}
	}
	return p, nil
}

// WithVendor applies an environment constraint to a copy of the job request.
func WithVendor(r domain.Requirements, vendor string) (domain.Requirements, error) {
	if vendor == "" {
		return r, nil
	}
	if r.GPU.IsZero() {
		return r, fmt.Errorf("environment requires a GPU")
	}
	if want := r.GPU.Vendor; want != "" && norm(want) != norm(vendor) {
		return r, fmt.Errorf("environment and GPU vendors conflict")
	}
	r.GPU.Vendor = vendor
	return r, nil
}

func (w *workingNode) place(r Request) (*choice, []string, string) {
	if w.blocked != "" {
		return nil, nil, w.blocked
	}
	if reason := r.Unavailable[w.ID]; reason != "" {
		return nil, nil, reason
	}
	var best *choice
	var ids []string
	var reason string
	merged, conflict := WithVendor(r.Requires, r.VendorByNode[w.ID])
	if conflict != nil {
		return nil, nil, conflict.Error()
	}
	r.Requires = merged
	// A candidate must not interrupt its own live condition. Protect the
	// trial graph only, so an unselected candidate has no effect on others.
	base := w.target
	if len(r.KeepRunning) > 0 {
		base = maps.Clone(base)
		for _, id := range r.KeepRunning {
			if a, ok := base[id]; ok {
				a.Held = true
				base[id] = a
			}
		}
	}
	err := w.visitSets(r.Requires, r.GPUSet, func(cards []domain.GPU) {
		if ids == nil {
			ids = []string{}
		}
		a := Allocation{Rank: r.Rank, RAM: r.Requires.RAM, VRAM: map[string]domain.Bytes{}, Exclusive: r.Requires.Scope(), Held: true}
		for _, c := range cards {
			a.VRAM[c.UUID] = r.Requires.GPU.VRAM
			ids = append(ids, c.UUID)
		}
		// Protect one CPU slot for the head job, accounting for commitments
		// from previous plans as well as this scheduling pass.
		if w.guard != nil && w.guard.cpu && len(cards) == 0 {
			for _, ledger := range []Allocations{w.target, w.future} {
				if ledger == nil {
					continue
				}
				usage, err := w.measure(ledger)
				if err != nil || usage.CPUOnly >= w.CPULimit()-1 {
					reason = "strict queue protects a CPU-only slot"
					return
				}
			}
		}
		if why := w.guard.check(a); why != "" {
			reason = why
			return
		}
		c, why := w.choose(base, r.ID, a, r.CanPreempt && w.future == nil, preference(w.Node, cards, r.Prefers))
		if w.future != nil {
			if c == nil {
				why = "handoff in progress: " + why
			} else {
				trial := maps.Clone(w.future)
				trial[r.ID] = a
				if _, err := w.measure(trial); err != nil {
					// This very set fits now, so explain the projected
					// conflict rather than a previously tried busy card.
					reason = "handoff target: " + err.Error()
					return
				}
			}
		}
		if better(c, best) {
			best = c
		}
		if reason == "" {
			reason = why
		}
	})
	if err != nil {
		return nil, nil, err.Error()
	}
	return best, ids, reason
}
