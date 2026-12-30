package scheduler

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"gdac/internal/domain"
)

func TestHandoffCardSelectionT86a(t *testing.T) {
	n := node("N", 16, 4, 8)
	n.Allocations["train"] = claim("a", 1, 16)
	image := claim("", 2, 4)
	image.VRAM["g1"] = 4 * gb
	target := Allocations{"train": claim("", 1, 16, "image"), "image": image}
	s := Snapshot{Nodes: []Node{n}, Queue: []Request{req("inference", 9, 4)}, Handoffs: map[string]Allocations{"N": target}}
	before, _ := json.Marshal(s)
	p, err := Schedule(s)
	if err != nil {
		t.Fatal(err)
	}
	checkJobs(t, p, "inference")
	if d := p.Dispatches[0]; !slices.Equal(d.GPUs, []string{"g2"}) || len(d.NewWaits) != 0 || len(d.Interrupts) != 0 {
		t.Fatal("must skip the tighter fit already promised to the receiver", d)
	}
	if p.Nodes["N"].Target["train"].Attempt != "a" || len(p.Nodes["N"].Target) != 2 || p.Nodes["N"].Peak.VRAM["g1"] != 4*gb {
		t.Fatal("confused projected peak with actual grants")
	}
	after, _ := json.Marshal(s)
	if !bytes.Equal(before, after) {
		t.Fatal("mutated input ledgers")
	}

	// If the spare disappears, even a higher priority job has to wait.
	s.Nodes[0].GPUs = n.GPUs[:2]
	p, err = Schedule(s)
	if err != nil || p.Waiting["inference"] == "" {
		t.Fatal(p, err)
	}
	checkJobs(t, p)
}

func TestHandoffExternalMeasurementsT86a(t *testing.T) {
	n := node("N", 16, 4)
	train := claim("a", 1, 16)
	train.RAM = 24 * gb
	n.Allocations["train"] = train
	n.Measured = map[string]Usage{"a": {RAM: 26 * gb, VRAM: map[string]domain.Bytes{"g0": 14 * gb}}}
	n.External = Usage{RAM: 30 * gb, VRAM: map[string]domain.Bytes{"g0": 14 * gb}}
	train.Attempt, train.WaitsFor = "", []string{"image"}
	image := claim("", 2, 16)
	image.RAM = 48 * gb
	l := req("L", 3, 4)
	l.Requires.RAM = 12 * gb
	s := Snapshot{Nodes: []Node{n}, Queue: []Request{l}, Handoffs: map[string]Allocations{"N": {"train": train, "image": image}}}
	p, err := Schedule(s)
	if err != nil {
		t.Fatal(err)
	}
	checkJobs(t, p, "L")
	s.Queue[0].Requires.RAM++
	p, err = Schedule(s)
	if err != nil {
		t.Fatal(err)
	}
	checkJobs(t, p)
}

func TestIncompleteHandoffCannotAuthorizeT86b(t *testing.T) {
	n := node("N", 16, 4)
	n.Allocations["train"] = claim("a", 1, 16)
	target := Allocations{"image": claim("", 2, 16)}
	s := Snapshot{Nodes: []Node{n}, Queue: []Request{req("L", 9, 4)}, Handoffs: map[string]Allocations{"N": target}}
	for _, partial := range []bool{false, true} {
		if partial {
			target["train"] = claim("", 1, 15, "image")
		}
		p, err := Schedule(s)
		if err != nil || p.Nodes["N"].Blocked == "" {
			t.Fatal(p, err)
		}
		checkJobs(t, p)
	}
	target["train"] = claim("", 1, 16, "image")
	s.Queue[0].ID = "image"
	if _, err := Schedule(s); err == nil {
		t.Fatal("receiver also allowed as a new candidate")
	}
}
