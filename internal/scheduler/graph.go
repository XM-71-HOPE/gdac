// Package scheduler computes plans from snapshots. It has no access to clocks,
// drivers, the network, process execution or persistent state.
package scheduler

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"gdac/internal/domain"
)

// Allocation is a complete claim bound to one node. A nonempty Attempt is
// still executing. A preempted job has no current Attempt. Held claims cannot
// be moved or resumed, e.g. while their execution status is uncertain.
type Allocation struct {
	domain.Rank
	Attempt    string                  `json:"attempt,omitempty"`
	Held       bool                    `json:"held,omitempty"`
	CanYield   bool                    `json:"can_yield,omitempty"`
	CanPreempt bool                    `json:"can_preempt,omitempty"`
	RAM        domain.Bytes            `json:"ram"`
	VRAM       map[string]domain.Bytes `json:"vram"`
	Exclusive  domain.Exclusive        `json:"exclusive,omitempty"`
	WaitsFor   []string                `json:"waits_for,omitempty"`
}

// Allocations is keyed by the job ID. At most one live claim per job exists.
// Values and their backing slices/maps are read-only throughout planning.
type Allocations map[string]Allocation

// Release may only be called after the execution and its resources have been
// reconciled. Splice paths through the retiring job to preserve old waits.
func (a Allocations) Release(job string) (Allocations, error) {
	v, ok := a[job]
	if !ok {
		return nil, fmt.Errorf("unknown allocation %q", job)
	}
	out := maps.Clone(a)
	delete(out, job)
	for id, p := range out {
		if !slices.Contains(p.WaitsFor, job) {
			continue
		}
		w := slices.DeleteFunc(slices.Clone(p.WaitsFor), func(t string) bool { return t == job })
		w = append(w, v.WaitsFor...)
		slices.Sort(w)
		p.WaitsFor = slices.Compact(w)
		out[id] = p
	}
	return out, nil
}

type graph struct {
	ids   []string
	reach [][]bool
}

func closure(a Allocations) (graph, error) {
	ids := slices.Sorted(maps.Keys(a))
	pos := map[string]int{}
	for i, id := range ids {
		pos[id] = i
	}
	g := graph{ids: ids, reach: make([][]bool, len(ids))}
	for i, id := range ids {
		g.reach[i] = make([]bool, len(ids))
		for _, other := range a[id].WaitsFor {
			j, ok := pos[other]
			if !ok || g.reach[i][j] {
				return graph{}, fmt.Errorf("%s has unknown or duplicate wait %q", id, other)
			}
			g.reach[i][j] = true
		}
	}
	for k := range ids {
		for i, row := range g.reach {
			if !row[k] {
				continue
			}
			for j, yes := range g.reach[k] {
				if yes {
					g.reach[i][j] = true
				}
			}
		}
	}
	for i, id := range ids {
		if g.reach[i][i] {
			return graph{}, fmt.Errorf("wait cycle involving %s", id)
		}
	}
	return g, nil
}

func (g graph) cpuPeak(a Allocations) (int, error) {
	weights := make([]domain.Bytes, len(g.ids))
	for i, id := range g.ids {
		if len(a[id].VRAM) == 0 {
			weights[i] = 1
		}
	}
	v, err := g.peak(weights)
	return int(v), err
}

func (a Allocations) CPUOnlyPeak() (int, error) {
	g, err := closure(a)
	if err != nil {
		return 0, err
	}
	return g.cpuPeak(a)
}

type Usage struct {
	CPUOnly int                     `json:"cpu_only_jobs,omitempty"`
	RAM     domain.Bytes            `json:"ram"`
	VRAM    map[string]domain.Bytes `json:"vram"`
}

// peak computes weighted width on the transitive closure via a capacitated
// bipartite matching. Each matched unit is reusable by comparable jobs.
// A path of length > 1 must allow reuse even if its middle job needs zero.
func (g graph) peak(weights []domain.Bytes) (domain.Bytes, error) {
	var sum domain.Bytes
	for _, w := range weights {
		if w < 0 || w > math.MaxInt64-sum {
			return 0, fmt.Errorf("invalid or overflowing resource total")
		}
		sum += w
	}
	n := len(weights)
	if n < 2 || sum == 0 {
		return sum, nil
	}
	src, sink := 2*n, 2*n+1
	net := make(network, 2*n+2)
	for i, w := range weights {
		if w == 0 {
			continue
		}
		net.add(src, i, w)
		net.add(n+i, sink, w)
		for j, yes := range g.reach[i] {
			if yes && weights[j] > 0 {
				net.add(i, n+j, min(w, weights[j]))
			}
		}
	}
	return sum - net.maxFlow(src, sink), nil
}

type arc struct {
	to, reverse int
	room        domain.Bytes
}

type network [][]arc

func (f network) add(from, to int, capacity domain.Bytes) {
	f[from] = append(f[from], arc{to, len(f[to]), capacity})
	f[to] = append(f[to], arc{from, len(f[from]) - 1, 0})
}

// Dinic's algorithm. Do not expand one vertex per byte of memory.
func (f network) maxFlow(src, sink int) domain.Bytes {
	var total domain.Bytes
	level, next := make([]int, len(f)), make([]int, len(f))
	queue := make([]int, 0, len(f))
	var push func(int, domain.Bytes) domain.Bytes
	push = func(u int, limit domain.Bytes) domain.Bytes {
		if u == sink {
			return limit
		}
		for ; next[u] < len(f[u]); next[u]++ {
			e := &f[u][next[u]]
			if e.room == 0 || level[e.to] != level[u]+1 {
				continue
			}
			d := push(e.to, min(limit, e.room))
			if d == 0 {
				continue
			}
			e.room -= d
			f[e.to][e.reverse].room += d
			return d
		}
		return 0
	}
	for {
		clear(level)
		clear(next)
		level[src] = 1
		queue = append(queue[:0], src)
		for head := 0; head < len(queue); head++ {
			u := queue[head]
			for _, e := range f[u] {
				if e.room > 0 && level[e.to] == 0 {
					level[e.to] = level[u] + 1
					queue = append(queue, e.to)
				}
			}
		}
		if level[sink] == 0 {
			return total
		}
		for {
			d := push(src, math.MaxInt64)
			if d == 0 {
				break
			}
			total += d
		}
	}
}
