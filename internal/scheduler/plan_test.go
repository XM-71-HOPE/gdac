package scheduler

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gdac/internal/domain"
)

const gb = domain.GiB

func node(id string, capacities ...domain.Bytes) Node {
	n := Node{ID: id, Concurrent: true, RAM: 64 * gb, Allocations: Allocations{}}
	for i, v := range capacities {
		n.GPUs = append(n.GPUs, domain.GPU{UUID: fmt.Sprintf("g%d", i), Name: fmt.Sprintf("card%d", i), VRAM: v * gb})
	}
	return n
}
func req(id string, p domain.Priority, vram domain.Bytes) Request {
	return Request{ID: id, Rank: domain.Rank{Priority: p}, CanPreempt: true,
		Requires: domain.Requirements{RAM: gb, GPU: domain.GPURequest{VRAM: vram * gb}}}
}
func claim(attempt string, p domain.Priority, vram domain.Bytes, waits ...string) Allocation {
	return Allocation{Rank: domain.Rank{Priority: p}, Attempt: attempt, CanYield: true,
		RAM: gb, VRAM: map[string]domain.Bytes{"g0": vram * gb}, WaitsFor: waits}
}
func plan(t *testing.T, nodes []Node, jobs ...Request) Plan {
	t.Helper()
	s := Snapshot{Nodes: nodes, Queue: jobs}
	before, _ := json.Marshal(s)
	p, err := Schedule(s)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(s)
	if string(before) != string(after) {
		t.Fatal("schedule mutated its input")
	}
	return p
}
func checkJobs(t *testing.T, p Plan, want ...string) {
	t.Helper()
	var got []string
	for _, d := range p.Dispatches {
		got = append(got, d.Job)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("want %v, got %+v", want, p)
	}
}
func release(t *testing.T, n *Node, id string) {
	t.Helper()
	a, err := n.Allocations.Release(id)
	if err != nil {
		t.Fatal(err)
	}
	n.Allocations = a
}

func TestRecoveryVersusQueuedJobT55(t *testing.T) {
	n := node("A", 16)
	n.Allocations["train"] = claim("", 1, 12)
	h, l := req("H", 4, 4), req("L", 3, 16)
	h.CanPreempt = false
	p := plan(t, []Node{n}, l, h)
	checkJobs(t, p, "H", "train")
	if !p.Dispatches[1].Resume || p.Waiting["L"] == "" {
		t.Fatal(p)
	}
	p = plan(t, []Node{n, node("B", 20)}, l)
	checkJobs(t, p, "L", "train")
	if p.Dispatches[0].Node != "B" || len(p.Dispatches[0].NewWaits) > 0 {
		t.Fatal(p)
	}
	p = plan(t, []Node{n}, l)
	checkJobs(t, p, "L")
	if len(p.Dispatches[0].Interrupts) != 0 || !slices.Equal(p.Dispatches[0].NewWaits, []string{"train"}) {
		t.Fatal(p)
	}
	l.CanPreempt = false
	checkJobs(t, plan(t, []Node{n}, l), "train")
}

func TestIndirectPriorityT56(t *testing.T) {
	n := node("N", 16)
	n.Allocations["A"] = claim("", 5, 14, "B")
	n.Allocations["B"] = claim("B.1", 2, 4)
	for _, priority := range []domain.Priority{3, 5, 6} {
		for _, vram := range []domain.Bytes{2, 3, 12, 13} {
			c := req("C", priority, vram)
			p := plan(t, []Node{n}, c)
			if vram > 2 && priority <= 5 {
				checkJobs(t, p)
				if p.Waiting["C"] == "" {
					t.Fatal("missing wait reason")
				}
				continue
			}
			checkJobs(t, p, "C")
			d := p.Dispatches[0]
			switch {
			case vram == 2:
				if len(d.NewWaits) != 0 {
					t.Fatal(d)
				}
			case vram <= 12:
				// B can stay alongside C. Borrow only A's suspended share.
				if !slices.Equal(d.NewWaits, []string{"A"}) || len(d.Interrupts) != 0 {
					t.Fatal(d)
				}
			default:
				if !slices.Equal(d.NewWaits, []string{"A", "B"}) || !maps.Equal(d.Interrupts, map[string]string{"B": "B.1"}) {
					t.Fatal(d)
				}
			}
			// Force the B handoff with an exclusive GPU to exercise both
			// indirect authorization and exactly one real interrupt.
			c.Requires.GPU.Exclusive = domain.ExclusiveGPU
			p = plan(t, []Node{n}, c)
			if priority <= 5 {
				checkJobs(t, p)
				continue
			}
			checkJobs(t, p, "C")
			if !maps.Equal(p.Dispatches[0].Interrupts, map[string]string{"B": "B.1"}) {
				t.Fatal(p)
			}
		}
	}
}

func TestStrictRecoveryT31T32(t *testing.T) {
	n := node("N", 16)
	n.Backfill = true
	n.Allocations = Allocations{"A": claim("", 1, 12, "B"), "B": claim("", 2, 14, "C"), "C": claim("C.1", 3, 4)}
	p := plan(t, []Node{n})
	checkJobs(t, p)
	if p.Nodes["N"].Peak.VRAM["g0"] != 14*gb {
		t.Fatal(p)
	}
	release(t, &n, "C")
	checkJobs(t, plan(t, []Node{n}), "B")
	release(t, &n, "B")
	checkJobs(t, plan(t, []Node{n}), "A")
	n.Allocations = Allocations{"A": claim("", 1, 12, "B", "C"), "B": claim("", 2, 8, "D"), "C": claim("", 2, 8, "D"), "D": claim("D.1", 3, 14)}
	p = plan(t, []Node{n})
	checkJobs(t, p)
	if p.Nodes["N"].Peak.VRAM["g0"] != 16*gb {
		t.Fatal(p)
	}
	release(t, &n, "D")
	checkJobs(t, plan(t, []Node{n}), "B", "C")
	release(t, &n, "B")
	checkJobs(t, plan(t, []Node{n}), "C")
}

func TestRemoveWaitWhenCapacityReturnsT33T35(t *testing.T) {
	n := node("N", 16)
	n.Allocations = Allocations{"A": claim("", 1, 12, "B", "C"), "B": claim("B.1", 2, 11), "C": claim("C.1", 3, 1), "D": claim("D.1", 2, 4)}
	release(t, &n, "B")
	checkJobs(t, plan(t, []Node{n}))
	release(t, &n, "D")
	p := plan(t, []Node{n})
	checkJobs(t, p, "A")
	if p.Nodes["N"].Target["C"].Attempt != "C.1" || p.Nodes["N"].Peak.VRAM["g0"] != 13*gb {
		t.Fatal(p)
	}
	n.Allocations = Allocations{"A": claim("", 1, 7, "C"), "B": claim("", 2, 7, "D"), "C": claim("C.1", 4, 2), "D": claim("D.1", 4, 2)}
	checkJobs(t, plan(t, []Node{n}), "B")
	b := n.Allocations["B"]
	b.Priority = 1
	b.Sequence = 9
	n.Allocations["B"] = b
	checkJobs(t, plan(t, []Node{n}), "A")
}

func TestProtectedIndirectClaimT42T43(t *testing.T) {
	n := node("N", 16)
	a := claim("", 1, 12, "B")
	a.CanYield = false
	n.Allocations = Allocations{"A": a, "B": claim("B.1", 2, 14)}
	checkJobs(t, plan(t, []Node{n}, req("C", 3, 8)))
	checkJobs(t, plan(t, []Node{n}, req("C", 3, 2)), "C")
	release(t, &n, "B")
	checkJobs(t, plan(t, []Node{n}, req("C", 3, 8)), "A")
	n.Allocations = Allocations{"A": a, "B": claim("", 2, 14, "C"), "C": claim("C.1", 3, 8)}
	release(t, &n, "B")
	p := plan(t, []Node{n})
	checkJobs(t, p)
	if p.Waiting["A"] != "waiting for C" {
		t.Fatal(p)
	}
}

func TestMinimizeDisruptionT41(t *testing.T) {
	n := node("N", 8)
	n.Allocations = Allocations{"A": claim("a", 1, 2), "B": claim("b", 1, 2), "C": claim("c", 1, 4)}
	r := req("R", 3, 4)
	p := plan(t, []Node{n}, r)
	checkJobs(t, p, "R")
	if !maps.Equal(p.Dispatches[0].Interrupts, map[string]string{"C": "c"}) {
		t.Fatal(p)
	}
	n.Allocations["C"] = claim("c", 2, 4)
	p = plan(t, []Node{n}, r)
	if !maps.Equal(p.Dispatches[0].Interrupts, map[string]string{"A": "a", "B": "b"}) {
		t.Fatal(p)
	}
}

func TestPriorityFirstT39T40(t *testing.T) {
	a, b := node("A", 16), node("B", 16)
	h, l := req("H", domain.Max, 16), req("L", 5, 8)
	h.Prefers.Node.ID = "A"
	l.Requires.Node.ID = "A"
	p := plan(t, []Node{b, a}, l, h)
	checkJobs(t, p, "H")
	if p.Dispatches[0].Node != "A" {
		t.Fatal(p)
	}
	a.Allocations["train"] = claim("train.1", 1, 16)
	p = plan(t, []Node{a, b}, h, l)
	checkJobs(t, p, "H", "L")
	if p.Dispatches[0].Node != "B" {
		t.Fatal(p)
	}
	a.Backfill = true
	a.Allocations = nil
	checkJobs(t, plan(t, []Node{a}, h, l, req("L2", 5, 8)), "H")
}

func TestStrictQueueHardwareAndHostRAMT44T63(t *testing.T) {
	n := node("N", 24, 12)
	h, l := req("H", 3, 20), req("L", 2, 8)
	h.Requires.RAM = 48 * gb
	h.CanPreempt = false
	busy := claim("old.1", 4, 24)
	busy.RAM = 16 * gb
	n.Allocations["old"] = busy
	for _, ram := range []domain.Bytes{32, 16} {
		l.Requires.RAM = ram * gb
		p := plan(t, []Node{n}, l, h)
		if ram == 32 {
			checkJobs(t, p)
			if p.Waiting["L"] == "" {
				t.Fatal(p)
			}
		} else {
			checkJobs(t, p, "L")
			if p.Dispatches[0].GPUs[0] != "g1" {
				t.Fatal(p)
			}
		}
	}
	n.Allocations = nil
	if plan(t, []Node{n}, l).Dispatches[0].GPUs[0] != "g1" {
		t.Fatal("did not prefer best fit")
	}
	h.Unavailable = map[string]string{"N": "package missing"}
	checkJobs(t, plan(t, []Node{n}, l, h), "L")
}

func TestNamedAndMatchedDevicesT45T46T49(t *testing.T) {
	n := node("A", 24, 16, 12, 12)
	n.Labels = []string{"local", "training"}
	for i, m := range []string{"4090", "4080", " 3060  Ti ", "3060 ti"} {
		g := &n.GPUs[i]
		g.Vendor = "NVIDIA"
		g.Model = m
		g.Labels = []string{"training"}
	}
	h := req("H", 2, 10)
	r := &h.Requires.GPU
	r.Count = 2
	r.SameModel = true
	r.Labels = []string{"training"}
	h.Prefers.GPU.Model = "4090"
	p := plan(t, []Node{n}, h)
	checkJobs(t, p, "H")
	if !slices.Equal(p.Dispatches[0].GPUs, []string{"g2", "g3"}) {
		t.Fatal(p)
	}
	slices.Reverse(n.GPUs)
	if !reflect.DeepEqual(p, plan(t, []Node{n}, h)) {
		t.Fatal("discovery order changed plan")
	}
	n.GPUs[0].Model = "3060 Ti Laptop GPU"
	checkJobs(t, plan(t, []Node{n}, h))
	n.GPUs[0].Model = "3060 ti"
	n.GPUs[0].Labels = nil
	checkJobs(t, plan(t, []Node{n}, h))
	r.Count = 0
	r.Cards = []string{"card2", "card3"}
	checkJobs(t, plan(t, []Node{n}, h))
	r.Labels = nil
	r.Cards = nil
	r.Count = domain.All
	r.SameModel = false
	r.VRAM = 13 * gb
	checkJobs(t, plan(t, []Node{n}, h))
	r.VRAM = 10 * gb
	if len(plan(t, []Node{n}, h).Dispatches[0].GPUs) != 4 {
		t.Fatal("partial all request")
	}
}

func TestExclusiveAndMultiCardT18T47T48(t *testing.T) {
	n := node("N", 16, 16)
	l, h := req("L", 1, 4), req("H", 2, 4)
	l.Requires.GPU.Cards = []string{"card1"}
	h.Requires.GPU.Cards = []string{"card0"}
	h.Requires.GPU.Exclusive = domain.ExclusiveGPU
	checkJobs(t, plan(t, []Node{n}, l, h), "H", "L")
	h.Requires.GPU.Exclusive = domain.ExclusiveNode
	checkJobs(t, plan(t, []Node{n}, l, h), "H")
	h.Priority = 0
	checkJobs(t, plan(t, []Node{n}, l, h), "L")
	n.Concurrent = false
	h.Requires.GPU.Exclusive = ""
	checkJobs(t, plan(t, []Node{n}, l, h), "L")
	n.Concurrent = true
	a := claim("A.1", 0, 12)
	a.VRAM["g1"] = 12 * gb
	n.Allocations["A"] = a
	h.Priority = 3
	h.Requires.GPU.VRAM = 8 * gb
	p := plan(t, []Node{n}, h)
	checkJobs(t, p, "H")
	if len(p.Dispatches[0].Interrupts) != 1 || p.Nodes["N"].Peak.VRAM["g1"] != 12*gb {
		t.Fatal(p)
	}
	n.Allocations = p.Nodes["N"].Target
	release(t, &n, "H")
	p = plan(t, []Node{n})
	checkJobs(t, p, "A")
	if len(p.Dispatches[0].GPUs) != 2 {
		t.Fatal(p)
	}
}

func TestResourceDeficitAndHoldT06T24T38(t *testing.T) {
	n := node("N", 16)
	n.Allocations = Allocations{"A": claim("", 1, 12, "B"), "B": claim("B.1", 3, 6), "D": claim("D.1", 2, 4)}
	r := req("new", 1, 4)
	checkJobs(t, plan(t, []Node{n}, r))
	n.External.VRAM = map[string]domain.Bytes{"g0": gb}
	p := plan(t, []Node{n}, req("high", 9, 10))
	if p.Nodes["N"].Blocked == "" || len(p.Nodes["N"].Target) != 3 {
		t.Fatal(p)
	}
	checkJobs(t, p)
	n.External = Usage{}
	n.Allocations = nil
	n.Unavailable = "stale resource sample"
	checkJobs(t, plan(t, []Node{n}, r))
	n.Unavailable = ""
	checkJobs(t, plan(t, []Node{n}, req("a", 2, 10), req("b", 2, 10)), "a")
	x, y := claim("", 2, 4, "R"), claim("", 1, 4, "R")
	x.RAM, y.RAM = 40*gb, 40*gb
	n.Allocations = Allocations{"X": x, "Y": y, "R": claim("R.1", 3, 16)}
	if !strings.Contains(plan(t, []Node{n}).Nodes["N"].Blocked, "RAM") {
		t.Fatal("missed future RAM conflict")
	}
	x.RAM = gb
	x.Exclusive = domain.ExclusiveGPU
	n.Allocations["X"] = x
	if !strings.Contains(plan(t, []Node{n}).Nodes["N"].Blocked, "conflict") {
		t.Fatal("missed future exclusive GPU conflict")
	}
}

func TestReborrowOnlyEligibleShareT29(t *testing.T) {
	n := node("N", 16)
	n.Allocations = Allocations{"A": claim("", 1, 8), "B": claim("", 3, 6)}
	checkJobs(t, plan(t, []Node{n}, req("X", 2, 10)), "X", "B")
	checkJobs(t, plan(t, []Node{n}, req("X", 2, 12)), "B", "A")
}

func TestReversePreemption(t *testing.T) {
	n := node("N", 16)
	a := claim("", 5, 12, "B")
	a.CanPreempt = true
	n.Allocations = Allocations{"A": a, "B": claim("B.1", 2, 14)}
	p := plan(t, []Node{n})
	checkJobs(t, p, "A")
	if p.Dispatches[0].Interrupts["B"] != "B.1" || !slices.Equal(p.Nodes["N"].Target["B"].WaitsFor, []string{"A"}) {
		t.Fatal(p)
	}
}

func TestReversalRetainsItsInterrupt(t *testing.T) {
	n := node("N", 16)
	a := claim("", 5, 12, "B")
	a.CanPreempt = true
	n.Allocations = Allocations{"A": a, "B": claim("B.1", 2, 14)}
	p := plan(t, []Node{n}, req("C", 8, 16))
	count := 0
	for _, d := range p.Dispatches {
		if d.Interrupts["B"] == "B.1" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("lost or repeated interrupt for B: %+v", p)
	}
}

func TestMeasuredMemoryChargedOnceT06(t *testing.T) {
	n := node("N", 16)
	n.Allocations["A"] = claim("A.1", domain.Max, 8)
	n.External = Usage{RAM: 40 * gb, VRAM: map[string]domain.Bytes{"g0": 10 * gb}}
	n.Measured = map[string]Usage{"A.1": {RAM: 32 * gb, VRAM: map[string]domain.Bytes{"g0": 9 * gb}}}
	r := req("B", 1, 6)
	r.Requires.RAM = 24 * gb
	p := plan(t, []Node{n}, r)
	checkJobs(t, p, "B")
	if p.Nodes["N"].Peak.VRAM["g0"] != 15*gb || p.Nodes["N"].Peak.RAM != 56*gb {
		t.Fatal(p)
	}
	r.Requires.GPU.VRAM = 7 * gb
	checkJobs(t, plan(t, []Node{n}, r))
	r.Requires.GPU.VRAM = 6 * gb
	delete(n.Measured, "A.1")
	checkJobs(t, plan(t, []Node{n}, r))
}

func TestLargeSharedCardStableChoice(t *testing.T) {
	n := node("n", 32)
	for i := range 32 {
		id := fmt.Sprintf("worker-%02d", i)
		n.Allocations[id] = claim(id, 1, 1)
	}
	p := plan(t, []Node{n}, req("H", 5, 16))
	checkJobs(t, p, "H")
	ids := p.Dispatches[0].NewWaits
	if len(ids) != 16 || ids[0] != "worker-00" || ids[15] != "worker-15" {
		t.Fatal(ids)
	}
	fixed := n.Allocations["worker-31"]
	fixed.CanYield = false
	n.Allocations["worker-31"] = fixed
	checkJobs(t, plan(t, []Node{n}, req("H", 5, 32)))
}

func TestCPUOnlyPlacementT80(t *testing.T) {
	n := node("A", 16)
	gpu, cpu, next := req("train", 5, 16), req("cpu", 4, 0), req("next", 3, 0)
	gpu.Requires.GPU.Exclusive = domain.ExclusiveGPU
	p := plan(t, []Node{n}, next, cpu, gpu)
	checkJobs(t, p, "train", "cpu")
	if len(p.Dispatches[1].GPUs) != 0 || p.Nodes["A"].Peak.CPUOnly != 1 || p.Nodes["A"].Peak.RAM != 2*gb {
		t.Fatal(p)
	}
	limit := 2
	n.MaxCPUOnlyJobs = &limit
	checkJobs(t, plan(t, []Node{n}, next, cpu, gpu), "train", "cpu", "next")
	limit = 0
	checkJobs(t, plan(t, []Node{n}, cpu, gpu), "train")
	limit = 1
	gpu.Requires.GPU.Exclusive = domain.ExclusiveNode
	checkJobs(t, plan(t, []Node{n}, cpu, gpu), "train")
	n.Concurrent = false
	checkJobs(t, plan(t, []Node{n}, next, cpu), "cpu")
}

func TestCPUOnlyRecoveryT80(t *testing.T) {
	n := node("A", 16)
	a := claim("prep.1", 1, 0)
	a.VRAM = nil
	n.Allocations["prep"] = a
	cpu := req("urgent", 3, 0)
	p := plan(t, []Node{n}, cpu)
	checkJobs(t, p, "urgent")
	if p.Dispatches[0].Interrupts["prep"] != "prep.1" || p.Nodes["A"].Peak.CPUOnly != 1 {
		t.Fatal(p)
	}
	n.Allocations = p.Nodes["A"].Target
	release(t, &n, "urgent")
	p = plan(t, []Node{n})
	checkJobs(t, p, "prep")
	if !p.Dispatches[0].Resume || len(p.Dispatches[0].GPUs) != 0 {
		t.Fatal(p)
	}
}

func TestStrictCPUOnlyQueueT80(t *testing.T) {
	n := node("A", 16)
	busy := claim("train.1", 9, 16)
	busy.RAM = 32 * gb
	n.Allocations["train"] = busy
	first, second := req("first", 5, 0), req("second", 4, 0)
	first.Requires.RAM = 48 * gb
	checkJobs(t, plan(t, []Node{n}, first, second))
	n.Backfill = true
	checkJobs(t, plan(t, []Node{n}, first, second), "second")
}

func TestStrictQueueReservesOneCPUSlot(t *testing.T) {
	n := node("A", 16)
	n.MaxCPUOnlyJobs = new(2)
	train := claim("train.1", 10, 16)
	train.RAM = 32 * gb
	n.Allocations["train"] = train
	h, l, m := req("H", 5, 0), req("L", 4, 0), req("M", 3, 0)
	h.Requires.RAM = 48 * gb
	l.Requires.RAM = 8 * gb
	p := plan(t, []Node{n}, h, l, m)
	checkJobs(t, p, "L")
	active := claim("L.1", 4, 0)
	active.RAM = 8 * gb
	active.VRAM = nil
	n.Allocations["L"] = active
	checkJobs(t, plan(t, []Node{n}, h, m))
	delete(n.Allocations, "train")
	checkJobs(t, plan(t, []Node{n}, h, m), "H")
}
