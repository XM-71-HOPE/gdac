package control

const NodeForgotten = "node_forgotten"

// ForgetNode is committed together with retirement. This is an administrative
// decision, not evidence that a process exited or a command never started.
// All allocations on the lost host disappear together (waits are host-local).
func (s *State) ForgetNode(node string) {
	for _, j := range s.Jobs {
		a := j.Latest()
		if a == nil || a.Node != node || a.Forgotten {
			continue
		}
		if j.Result == Succeeded {
			for ref, p := range j.Publications {
				if p.Status == Reserved {
					p.Status, p.Error = PublishFailed, NodeForgotten
					j.Publications[ref] = p
					j.Revision++
				}
			}
		}
		if a.Released && j.Allocation == nil && (j.Result != "" || !j.Started) {
			// A closed, released job or a failed admission returned to the queue.
			continue
		}
		if j.close(Failed) {
			j.Problem = NodeForgotten
		}
		a.Forgotten = true
		j.Allocation = nil
		j.Revision++
	}
	delete(s.Handoffs, node)
	delete(s.NodePolicies, node)
	delete(s.Storage, node)
	for _, v := range s.Catalog.Versions {
		delete(v.Replicas, node)
	}
	for _, t := range s.Catalog.Transfers {
		if !t.Done && (t.Source == node || t.Target == node) {
			t.Done, t.Error = true, NodeForgotten
		}
	}
	for digest, p := range s.Catalog.Pruning {
		// Never release another node's live delete. Its receipt or startup
		// reconciliation will settle it, even if its coordinator is gone.
		pending := s.Storage[p.Target]
		unissued := pending == nil || pending.ID != p.ID || pending.Result != nil
		if p.Target == node || p.Verifier != "" && (p.Verifier == node || p.Keep == node) && unissued {
			delete(s.Catalog.Pruning, digest)
		}
	}
}
