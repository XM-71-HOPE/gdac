package control

import (
	"slices"

	"gdac/internal/scheduler"
)

// PreparationOrder runs placement on a private snapshot with one node.
// Only readiness of an unstarted job is hypothetical. No plan escapes.
func (s *State) PreparationOrder(node string, f Fleet) []string {
	snap, _ := s.Build(f)
	idx := slices.IndexFunc(snap.Nodes, func(n scheduler.Node) bool { return n.ID == node })
	if idx < 0 || snap.Nodes[idx].Unavailable != "" {
		return nil
	}
	n := snap.Nodes[idx]
	snap.Nodes = []scheduler.Node{n}
	snap.Queue = slices.DeleteFunc(snap.Queue, func(r scheduler.Request) bool {
		j := s.Jobs[r.ID]
		if j.Started {
			return false
		}
		if s.runtimeProblem(j, node, f[node]) != "" {
			return true
		}
		if j.Rejected[node] != "" || f[node].Prepared[r.ID].Failed && f[node].Prepared[r.ID].Generation == j.Generation {
			return true
		}
		merged, err := scheduler.WithVendor(r.Requires, r.VendorByNode[node])
		if err != nil || n.MatchesPlacement(merged, r.GPUSet) != nil {
			return true
		}
		_, _, err = s.Catalog.Resolve(j, node, false, nil)
		return err != nil
	})
	for i, r := range snap.Queue {
		if !s.Jobs[r.ID].Started {
			snap.Queue[i].Unavailable = nil
		}
	}
	plan, err := scheduler.Schedule(snap)
	if err != nil {
		return nil
	}
	slots := f[node].Policy.Lookahead()
	chosen := map[string]bool{}
	var ids []string
	// Receivers are absent from the normal queue until the handoff settles.
	// A restarting executor needs to recheck their prepared instances even
	// with zero speculative lookahead. This grants no right to launch.
	if h := s.Handoffs[node]; h != nil && len(h.Target) > 0 {
		for _, d := range h.Plan {
			j := s.Jobs[d.Job]
			p := f[node].Prepared[d.Job]
			if j.Started || j.Result != "" || j.Intent != Run || j.Rejected[node] != "" || s.runtimeProblem(j, node, f[node]) != "" ||
				p.Failed && p.Generation == j.Generation || s.WaitingFor(j, f.Live) != "" {
				continue
			}
			if _, err := s.CheckNode(j, n); err == nil {
				ids = append(ids, j.ID)
			}
		}
	}
	for _, d := range plan.Dispatches {
		if !s.Jobs[d.Job].Started {
			chosen[d.Job] = true
			ids = append(ids, d.Job)
		}
	}
	slices.SortStableFunc(snap.Queue, func(a, b scheduler.Request) int { return a.Rank.Compare(b.Rank) })
	var extra []string
	for _, r := range snap.Queue {
		j := s.Jobs[r.ID]
		if chosen[r.ID] || j.Started {
			continue
		}
		p := f[node].Prepared[r.ID]
		if p.Generation == j.Generation && (p.Instance != "" || p.Problem == Preparing) {
			slots--
			continue
		}
		extra = append(extra, r.ID)
	}
	return append(ids, extra[:min(len(extra), max(0, slots))]...)
}

const Preparing = "preparing environment"
