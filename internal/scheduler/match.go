package scheduler

import (
	"fmt"
	"slices"
	"strings"

	"gdac/internal/domain"
)

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func allLabels(have, need []string) bool {
	for _, s := range need {
		if !slices.Contains(have, s) {
			return false
		}
	}
	return true
}

func matches(c domain.GPU, m domain.GPUMatch) bool {
	return (m.Vendor == "" || norm(m.Vendor) == norm(c.Vendor)) &&
		(m.Model == "" || norm(m.Model) == norm(c.Model)) && allLabels(c.Labels, m.Labels)
}

// Each specified preference field counts once if the whole set matches.
// The score is only used after comparing disruption costs.
func preference(n Node, cards []domain.GPU, p domain.Preference) int {
	score := 0
	if p.Node.ID != "" && p.Node.ID == n.ID {
		score++
	}
	if len(p.Node.Labels) > 0 && allLabels(n.Labels, p.Node.Labels) {
		score++
	}
	vendor, model, labels := p.GPU.Vendor != "", p.GPU.Model != "", len(p.GPU.Labels) > 0
	for _, c := range cards {
		vendor = vendor && norm(c.Vendor) == norm(p.GPU.Vendor)
		model = model && norm(c.Model) == norm(p.GPU.Model)
		labels = labels && allLabels(c.Labels, p.GPU.Labels)
	}
	for _, ok := range []bool{vendor, model, labels} {
		if ok {
			score++
		}
	}
	return score
}

// MatchError keeps the reason machine-readable without making clients
// parse the text used in scheduling diagnostics.
type MatchError struct {
	Code    string
	message string
}

func (e *MatchError) Error() string { return e.message }

func mismatch(code, format string, args ...any) error {
	return &MatchError{Code: code, message: fmt.Sprintf(format, args...)}
}

// GPUSet is resolved by the control plane, never supplied by a job spec.
// A snapshot keeps it separate from count, card names and other constraints.
type GPUSet struct {
	Node  string   `json:"node"`
	UUIDs []string `json:"uuids"`
}

// visitSets checks the idle hardware, without current load. It never silently
// shrinks an "all" or named request. A nil visitor only tests existence.
func (n Node) visitSets(r domain.Requirements, bound *GPUSet, visit func([]domain.GPU)) error {
	g := r.GPU
	if bound == nil && g.SameAs != "" && g.SameAs != "self" {
		return mismatch("gpu_start_pending", "same_as requires the first GPU placement of %s", g.SameAs)
	}
	if bound != nil {
		if n.ID != bound.Node {
			return mismatch("gpu_node", "same_as requires node %q", bound.Node)
		}
		if len(bound.UUIDs) == 0 || g.IsZero() {
			return mismatch("gpu_set", "same_as requires a nonempty GPU set")
		}
		for i, uuid := range bound.UUIDs {
			if uuid == "" || slices.Contains(bound.UUIDs[:i], uuid) || !slices.ContainsFunc(n.GPUs, func(c domain.GPU) bool { return c.UUID == uuid }) {
				return mismatch("gpu_missing", "same_as requires GPU %q on %s, currently unavailable", uuid, n.ID)
			}
		}
	}
	if r.Node.ID != "" && n.ID != r.Node.ID {
		return mismatch("node_id", "requires node %q", r.Node.ID)
	}
	for _, label := range r.Node.Labels {
		if !slices.Contains(n.Labels, label) {
			return mismatch("node_label", "missing node label %q", label)
		}
	}
	if r.RAM > n.RAM {
		return mismatch("ram", "requires %s RAM, node has %s", r.RAM, n.RAM)
	}
	if g.IsZero() {
		if n.CPULimit() <= 0 {
			return mismatch("cpu_disabled", "CPU-only jobs disabled")
		}
		if visit != nil {
			visit([]domain.GPU{})
		}
		return nil
	}
	count := int(g.Count)
	switch {
	case g.Count == domain.All:
		count = len(n.GPUs)
	case len(g.Cards) > 0:
		count = len(g.Cards)
	case count == 0 && bound != nil:
		count = len(bound.UUIDs)
	case count == 0:
		count = 1
	}
	if bound != nil && count != len(bound.UUIDs) {
		return mismatch("gpu_set", "same_as requires %d GPUs, selector requests %d", len(bound.UUIDs), count)
	}
	var eligible []domain.GPU
	var largest domain.Bytes
	unknown := false
	for _, c := range n.GPUs {
		if bound != nil && !slices.Contains(bound.UUIDs, c.UUID) {
			continue
		}
		largest = max(largest, c.VRAM)
		if len(g.Cards) > 0 && !slices.Contains(g.Cards, c.Name) {
			continue
		}
		if c.VRAM < g.VRAM {
			continue
		}
		if ((g.SameModel || g.Model != "") && norm(c.Model) == "") ||
			((g.SameModel || g.Vendor != "") && norm(c.Vendor) == "") {
			unknown = true
			continue
		}
		if matches(c, g.GPUMatch) {
			eligible = append(eligible, c)
		}
	}
	found := false
	var choose func(int, []domain.GPU)
	choose = func(start int, set []domain.GPU) {
		if len(set) == count {
			found = true
			if visit != nil {
				visit(set)
			}
			return
		}
		for i := start; i <= len(eligible)-(count-len(set)); i++ {
			c := eligible[i]
			if g.SameModel && len(set) > 0 &&
				(norm(c.Vendor) != norm(set[0].Vendor) || norm(c.Model) != norm(set[0].Model)) {
				continue
			}
			choose(i+1, append(set, c))
			if found && visit == nil {
				return
			}
		}
	}
	choose(0, nil)
	if !found {
		if largest < g.VRAM {
			return mismatch("vram", "requires %s VRAM per GPU, largest GPU has %s", g.VRAM, largest)
		}
		if unknown {
			return mismatch("gpu_unverified", "required GPU properties are unverified")
		}
		if bound != nil {
			return mismatch("gpu_set", "same_as GPUs %v do not satisfy all GPU requirements", bound.UUIDs)
		}
		if count == 1 {
			return mismatch("gpu_match", "no matching GPU")
		}
		return mismatch("gpu_set", "no matching set of %d GPUs", count)
	}
	return nil
}

// MatchesIdle performs only structural and hardware checks. It makes no
// reservation and intentionally ignores contention with existing jobs.
func (n Node) MatchesIdle(r domain.Requirements) error {
	return n.MatchesPlacement(r, nil)
}

// MatchesPlacement checks the same physical candidate set used by Schedule.
func (n Node) MatchesPlacement(r domain.Requirements, bound *GPUSet) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if len(n.GPUs) == 0 {
		return mismatch("no_gpu", "no managed GPUs")
	}
	return n.visitSets(r, bound, nil)
}
