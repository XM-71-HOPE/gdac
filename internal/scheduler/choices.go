package scheduler

import (
	"cmp"
	"maps"
	"slices"

	"gdac/internal/domain"
)

type choice struct {
	node       *workingNode
	target     Allocations
	dispatch   Dispatch
	highest    domain.Priority
	preference int
	slack      domain.Bytes
}

func better(x, y *choice) bool {
	if x == nil {
		return false
	}
	if y == nil {
		return true
	}
	a, b := x.dispatch, y.dispatch
	if (len(a.NewWaits) == 0) != (len(b.NewWaits) == 0) {
		return len(a.NewWaits) == 0
	}
	return cmp.Or(
		cmp.Compare(x.highest, y.highest),
		cmp.Compare(len(a.Interrupts), len(b.Interrupts)),
		cmp.Compare(y.preference, x.preference),
		cmp.Compare(x.slack, y.slack),
		cmp.Compare(a.Node, b.Node),
		slices.Compare(a.GPUs, b.GPUs),
		cmp.Compare(len(a.NewWaits), len(b.NewWaits)),
		slices.Compare(a.NewWaits, b.NewWaits),
	) < 0
}

// choose adds one sink. The only new reachable target is that sink, so every
// predecessor of a proposed victim must consent too. Existing incoming paths
// during a reverse preemption do not need new consent.
func (w *workingNode) choose(base Allocations, id string, a Allocation, canPreempt bool, pref int) (*choice, string) {
	start := maps.Clone(base)
	start[id] = a
	g, err := closure(start)
	if err != nil {
		return nil, err.Error()
	}
	gpus := slices.Sorted(maps.Keys(a.VRAM))
	makeChoice := func(target Allocations, u Usage, d Dispatch, highest domain.Priority) *choice {
		d.Job, d.Node, d.GPUs = id, w.ID, gpus
		c := &choice{node: w, target: target, dispatch: d, highest: highest, preference: pref}
		for _, card := range w.GPUs {
			if _, ok := a.VRAM[card.UUID]; ok {
				c.slack += w.budget(card) - u.VRAM[card.UUID]
			}
		}
		return c
	}
	usage, err := w.measure(start)
	if err == nil {
		return makeChoice(start, usage, Dispatch{}, domain.Min), ""
	}
	reason := err.Error()
	if !canPreempt {
		return nil, reason + " (active preemption disabled)"
	}

	sink, _ := slices.BinarySearch(g.ids, id)
	var victims []int
	for j, v := range g.ids {
		if v == id || g.reach[j][sink] {
			continue
		}
		allowed := true
		for k, other := range g.ids {
			if (k != j && !g.reach[k][j]) || g.reach[k][sink] {
				continue
			}
			b := start[other]
			if b.Held || !b.CanYield || b.Priority >= a.Priority {
				allowed = false
				break
			}
		}
		if allowed {
			victims = append(victims, j)
		}
	}
	// Independent running claims with identical costs and measurements are
	// interchangeable in this choice. Trying only the first remaining ID
	// represents every cardinality and preserves the stable tie break.
	isolated := make([]bool, len(g.ids))
	for _, i := range victims {
		isolated[i] = start[g.ids[i]].Attempt != ""
		for k := range g.ids {
			if g.reach[k][i] || g.reach[i][k] {
				isolated[i] = false
				break
			}
		}
	}
	equivalent := func(i, k int) bool {
		if !isolated[i] || !isolated[k] {
			return false
		}
		x, y := start[g.ids[i]], start[g.ids[k]]
		if x.Priority != y.Priority || x.RAM != y.RAM || x.Exclusive != y.Exclusive || !maps.Equal(x.VRAM, y.VRAM) {
			return false
		}
		u, v := w.Measured[x.Attempt], w.Measured[y.Attempt]
		return u.attributedRAM() == v.attributedRAM() && maps.Equal(u.VRAM, v.VRAM)
	}
	// Enumerate incomparable direct victims. Once a set fits, its supersets
	// cannot improve the priority ceiling, interrupt count or best-fit score.
	var best *choice
	var search func(int, []int)
	search = func(first int, set []int) {
		if len(set) > 0 {
			c := w.trial(g, start, sink, set, makeChoice)
			if c != nil {
				if better(c, best) {
					best = c
				}
				return
			}
		}
		// Adding more edges to the new sink can only reduce simultaneous
		// demand. If even the optimistic superset fails, no subset fits.
		if len(victims)-first >= 8 && w.trial(g, start, sink, append(slices.Clone(set), victims[first:]...), makeChoice) == nil {
			return
		}
		for k := first; k < len(victims); k++ {
			i := victims[k]
			if slices.ContainsFunc(victims[first:k], func(j int) bool { return equivalent(i, j) }) {
				continue
			}
			if slices.ContainsFunc(set, func(j int) bool { return g.reach[i][j] || g.reach[j][i] }) {
				continue
			}
			search(k+1, append(set, i))
		}
	}
	search(0, nil)
	if best == nil {
		return nil, reason + " (no authorized handoff fits)"
	}
	return best, ""
}

func (w *workingNode) trial(g graph, start Allocations, sink int, set []int,
	build func(Allocations, Usage, Dispatch, domain.Priority) *choice) *choice {
	target := maps.Clone(start)
	d := Dispatch{Interrupts: map[string]string{}}
	for _, i := range set {
		job := g.ids[i]
		b := target[job]
		b.WaitsFor = append(slices.Clone(b.WaitsFor), g.ids[sink])
		slices.Sort(b.WaitsFor)
		if b.Attempt != "" {
			d.Interrupts[job] = b.Attempt
			b.Attempt = ""
		}
		target[job] = b
	}
	u, err := w.measure(target)
	if err != nil {
		return nil
	}
	highest := domain.Min
	for k, other := range g.ids {
		if g.reach[k][sink] {
			continue
		}
		for _, i := range set {
			if i == k || g.reach[k][i] {
				d.NewWaits = append(d.NewWaits, other)
				highest = max(highest, start[other].Priority)
				break
			}
		}
	}
	return build(target, u, d, highest)
}
