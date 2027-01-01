package scheduler

import (
	"fmt"
	"maps"
	"slices"

	"gdac/internal/domain"
)

// Node budgets exclude the operating system's safety margin. External holds
// measured usage outside the graph; never charge a managed process twice.
type Node struct {
	MaxCPUOnlyJobs *int             `json:"max_cpu_only_jobs,omitempty"`
	Measured       map[string]Usage `json:"measured,omitempty"`
	ID             string           `json:"id"`
	Labels         []string         `json:"labels,omitempty"`
	RAM            domain.Bytes     `json:"ram"`
	GPUs           []domain.GPU     `json:"gpus"`
	Concurrent     bool             `json:"concurrent"`
	Backfill       bool             `json:"backfill"`
	External       Usage            `json:"external,omitempty"`
	Unavailable    string           `json:"unavailable,omitempty"`
	Allocations    Allocations      `json:"allocations,omitempty"`
}

func (n Node) CPULimit() int {
	if n.MaxCPUOnlyJobs != nil {
		return *n.MaxCPUOnlyJobs
	}
	return 1
}

func (n Node) validate() error {
	if n.CPULimit() < 0 {
		return fmt.Errorf("negative CPU-only limit on %s", n.ID)
	}
	if n.ID == "" || n.RAM <= 0 || len(n.GPUs) == 0 || n.External.RAM < 0 {
		return fmt.Errorf("node needs an ID, positive RAM, GPUs and nonnegative external usage")
	}
	// A Worker advertises its measurements before the voter attaches the
	// ledger. Reject inconsistent samples here, even without allocations.
	if n.External.RAMStatus != "" || n.External.RAMLowerBound != 0 {
		return fmt.Errorf("node RAM requires a complete aggregate")
	}
	for _, u := range n.Measured {
		if !u.validRAM() {
			return fmt.Errorf("invalid attempt RAM sample on %s", n.ID)
		}
	}
	cards, names := map[string]bool{}, map[string]bool{}
	var sum domain.Bytes
	for _, c := range n.GPUs {
		if c.UUID == "" || cards[c.UUID] || c.VRAM <= 0 || (c.Name != "" && names[c.Name]) {
			return fmt.Errorf("invalid GPU, duplicate UUID or ambiguous name on %s", n.ID)
		}
		cards[c.UUID], names[c.Name] = true, true
		if c.VRAM > 1<<63-1-sum {
			return fmt.Errorf("total VRAM overflows on %s", n.ID)
		}
		sum += c.VRAM
	}
	for id, b := range n.External.VRAM {
		if !cards[id] || b < 0 {
			return fmt.Errorf("invalid external usage on %s/%s", n.ID, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(n.Allocations)) {
		a := n.Allocations[id]
		if id == "" || a.RAM <= 0 || (len(a.VRAM) == 0 && a.Exclusive == domain.ExclusiveGPU) || !a.Exclusive.Valid() || (a.Attempt != "" && len(a.WaitsFor) > 0) {
			return fmt.Errorf("invalid allocation %q on %s", id, n.ID)
		}
		for gpu, b := range a.VRAM {
			if !cards[gpu] || b <= 0 {
				return fmt.Errorf("invalid allocation on GPU %s for %s", gpu, id)
			}
		}
	}
	_, err := closure(n.Allocations)
	return err
}

func conflict(concurrent bool, x, y Allocation) bool {
	if !concurrent || x.Exclusive == domain.ExclusiveNode || y.Exclusive == domain.ExclusiveNode {
		return true
	}
	if x.Exclusive == domain.ExclusiveGPU || y.Exclusive == domain.ExclusiveGPU {
		for id := range x.VRAM {
			if _, ok := y.VRAM[id]; ok {
				return true
			}
		}
	}
	return false
}

// measure checks every combination which could run concurrently, including
// jobs that are currently suspended. It returns the peaks even on a deficit.
func (n Node) measure(a Allocations) (Usage, error) {
	g, err := closure(a)
	if err != nil {
		return Usage{}, err
	}
	weights := make([]domain.Bytes, len(g.ids))
	for i, id := range g.ids {
		weights[i] = max(a[id].RAM, n.Measured[a[id].Attempt].attributedRAM())
	}
	ram, err := g.peak(weights)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{RAM: ram, VRAM: map[string]domain.Bytes{}}
	u.CPUOnly, err = g.cpuPeak(a)
	if err != nil {
		return u, err
	}
	if u.CPUOnly > n.CPULimit() {
		return u, fmt.Errorf("CPU-only jobs need %d slots, limit %d", u.CPUOnly, n.CPULimit())
	}
	for _, c := range n.GPUs {
		for i, id := range g.ids {
			weights[i] = max(a[id].VRAM[c.UUID], n.Measured[a[id].Attempt].VRAM[c.UUID])
		}
		b, err := g.peak(weights)
		if err != nil {
			return Usage{}, err
		}
		u.VRAM[c.UUID] = b
	}
	if err := g.checkSharing(a, n.Concurrent); err != nil {
		return u, err
	}
	if u.RAM > n.RAM-n.External.RAM {
		return u, fmt.Errorf("RAM needs %s, available %s", u.RAM, max(0, n.RAM-n.External.RAM))
	}
	for _, c := range n.GPUs {
		free := n.budget(c)
		if u.VRAM[c.UUID] > free {
			return u, fmt.Errorf("GPU %s needs %s, available %s", c.UUID, u.VRAM[c.UUID], max(0, free))
		}
	}
	return u, nil
}

// CheckSharing also bounds policy changes by existing recovery commitments.
// A chain of preemptions is safe on a node that runs one job at a time.
func (a Allocations) CheckSharing(concurrent bool) error {
	g, err := closure(a)
	if err != nil {
		return err
	}
	return g.checkSharing(a, concurrent)
}

func (g graph) checkSharing(a Allocations, concurrent bool) error {
	for i, x := range g.ids {
		for j := 0; j < i; j++ {
			y := g.ids[j]
			if !g.reach[i][j] && !g.reach[j][i] && conflict(concurrent, a[x], a[y]) {
				return fmt.Errorf("concurrency conflict between %s and %s", y, x)
			}
		}
	}
	return nil
}

func (n Node) budget(c domain.GPU) domain.Bytes { return c.VRAM - n.External.VRAM[c.UUID] }

// normalize subtracts attributable usage exactly once from the raw measured
// total. measure adds the greater of the request and the observation. On an
// interrupt the observation disappears, but the full request is retained.
func (n *Node) normalize() error {
	n.External.VRAM = maps.Clone(n.External.VRAM)
	seen := map[string]bool{}
	for _, a := range n.Allocations {
		if a.Attempt == "" {
			continue
		}
		if seen[a.Attempt] {
			return fmt.Errorf("duplicate attempt %s", a.Attempt)
		}
		seen[a.Attempt] = true
		u, ok := n.Measured[a.Attempt]
		if !ok {
			continue
		}
		n.External.RAM = max(0, n.External.RAM-u.attributedRAM())
		for id, v := range u.VRAM {
			if v < 0 {
				return fmt.Errorf("negative GPU sample for %s", a.Attempt)
			}
			if _, known := n.External.VRAM[id]; known {
				n.External.VRAM[id] = max(0, n.External.VRAM[id]-v)
			}
		}
	}
	if _, ok := n.Measured[""]; ok {
		return fmt.Errorf("measurement without an attempt ID")
	}
	return nil
}
