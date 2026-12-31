package scheduler

import (
	"encoding/json"
	"slices"
	"testing"

	"gdac/internal/domain"
)

func TestGPUSetT90(t *testing.T) {
	n := node("desk", 16, 16, 16)
	for i := range n.GPUs {
		n.GPUs[i].Model = "A"
		n.GPUs[i].Vendor = "NVIDIA"
	}
	n.GPUs[1].Model = "B"
	n.GPUs[2].Labels = []string{"fast"}
	r := req("peer", 1, 4)
	r.Requires.GPU.SameAs = "source"
	r.GPUSet = &GPUSet{Node: n.ID, UUIDs: []string{"g2", "g0"}}
	r.Prefers.GPU.Model = "B"
	data, err := json.Marshal(Snapshot{Nodes: []Node{node("alt", 16, 16, 16), n}, Queue: []Request{r}})
	if err != nil {
		t.Fatal(err)
	}
	var snap Snapshot
	if err = json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	p, err := Schedule(snap)
	if err != nil || len(p.Dispatches) != 1 || p.Dispatches[0].Node != "desk" || !slices.Equal(p.Dispatches[0].GPUs, []string{"g0", "g2"}) {
		t.Fatal(p, err)
	}
	if u := p.Nodes[n.ID].Peak; u.VRAM["g0"] != 4*gb || u.VRAM["g2"] != 4*gb || u.VRAM["g1"] != 0 {
		t.Fatal(u)
	}
	for _, change := range []func(*Request){
		func(r *Request) { r.GPUSet = nil },
		func(r *Request) { r.GPUSet = &GPUSet{Node: "other", UUIDs: []string{"g0"}} },
		func(r *Request) { r.GPUSet = &GPUSet{Node: n.ID, UUIDs: []string{"g0", "g0"}} },
		func(r *Request) { r.GPUSet = &GPUSet{Node: n.ID, UUIDs: []string{"g0", "gone"}} },
		func(r *Request) { r.Requires.Node.ID = "other" },
		func(r *Request) { r.Requires.GPU.Count = 1 },
		func(r *Request) { r.Requires.GPU.Count = domain.All },
		func(r *Request) { r.Requires.GPU.Cards = []string{"card1", "card2"} },
		func(r *Request) { r.Requires.GPU.Labels = []string{"fast"} },
		func(r *Request) { r.Requires.GPU.Model = "B" },
		func(r *Request) { r.Requires.GPU.Vendor = "AMD" },
		func(r *Request) { r.Requires.GPU.VRAM = 17 * gb },
		func(r *Request) {
			r.Requires.GPU.SameModel = true
			r.GPUSet = &GPUSet{Node: n.ID, UUIDs: []string{"g0", "g1"}}
		},
	} {
		bad := r
		change(&bad)
		if n.MatchesPlacement(bad.Requires, bad.GPUSet) == nil || len(plan(t, []Node{n}, bad).Dispatches) > 0 {
			t.Fatal("conflict accepted", bad)
		}
	}
	r.Requires.GPU.Cards = []string{"card2", "card0"}
	r.Requires.GPU.SameModel = true
	if len(plan(t, []Node{n}, r).Dispatches) != 1 {
		t.Fatal("compatible selector rejected")
	}
}

func TestGPUSetPreemptionT90(t *testing.T) {
	n := node("A", 16, 16)
	n.Allocations["train"] = claim("a1", 1, 16)
	r := req("peer", 2, 8)
	r.Requires.GPU.SameAs = "train"
	r.GPUSet = &GPUSet{Node: n.ID, UUIDs: []string{"g0"}}
	p := plan(t, []Node{n}, r)
	if len(p.Dispatches) != 1 || p.Dispatches[0].Interrupts["train"] != "a1" || !slices.Equal(p.Dispatches[0].GPUs, []string{"g0"}) {
		t.Fatal(p)
	}
	r.CanPreempt = false
	if len(plan(t, []Node{n}, r).Dispatches) != 0 {
		t.Fatal("used spare without preemption")
	}
}
