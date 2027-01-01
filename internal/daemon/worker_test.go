package daemon

import (
	"encoding/json"
	"strings"
	"testing"

	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func TestWorkerViewRedaction(t *testing.T) {
	m := scheduler.Node{ID: "rented", RAM: 16, GPUs: []domain.GPU{{UUID: "v", VRAM: 16}}}
	f := control.Fleet{"rented": {Hardware: m, Session: "lease"}}
	j := &control.Job{ID: "test"}
	j.Spec.Description = "private-notes"
	j.Spec.Commands = domain.Commands{Start: "private-script", Finalize: "private-finalize"}
	j.Spec.Requires.RAM = 1
	j.Spec.Requires.GPU.VRAM = 1
	other := *j
	other.ID = "unrelated"
	other.Spec.Requires.Node.ID = "home"
	st := &control.State{Jobs: map[string]*control.Job{"test": j, "unrelated": &other}}
	st.Catalog.Versions = map[string]*control.Version{"a@1.0.0": {Replicas: map[string]control.Replica{"rented": {Origin: "auto"}, "home": {Path: "private-link"}}}}
	v := cluster.View{Network: cluster.Network{Nodes: map[string]cluster.Participant{"rented": {Phase: cluster.Active, Role: cluster.Worker}, "home": {Phase: cluster.Active, Role: cluster.Compute}}}}
	view := func() remoteView { return scopedView(st, v, "rented", f, true) }
	redacted := func() {
		got := view()
		b, err := json.Marshal(got)
		if err != nil || got.State.Jobs["test"] == nil || got.State.Jobs["unrelated"] != nil || strings.Contains(string(b), "private-") {
			t.Fatalf("bad scope %s %v", b, err)
		}
	}
	redacted()
	j.Spec.Requires.GPU.SameAs = other.ID
	if got := view(); got.State.Jobs[j.ID] != nil || len(got.Prepare) != 0 {
		t.Fatal("unbound follower reached worker")
	}
	other.Started = true
	other.Result = control.Succeeded
	other.Attempts = []*control.Attempt{{Node: "home", GPUs: []string{"v"}, Main: control.Command{Kind: "start", Phase: control.Exited}}}
	if got := view(); got.State.Jobs[j.ID] != nil {
		t.Fatal("unrelated worker received candidate")
	}
	other.Attempts[0].Node = "rented"
	got := view()
	if set := got.GPUSets[j.ID]; set == nil || set.Node != "rented" || len(set.UUIDs) != 1 || set.UUIDs[0] != "v" ||
		got.State.Jobs[j.ID] == nil || got.State.Jobs[j.ID].Spec.Requires.GPU.SameAs != "" || j.Spec.Requires.GPU.SameAs != other.ID {
		t.Fatal("worker needs the local set only", got.GPUSets)
	}
	other.Attempts = nil
	other.Started = false
	other.Result = ""
	j.Spec.Requires.GPU.SameAs = ""
	a := &control.Attempt{ID: "one", Node: "rented", Main: control.Command{Kind: "start", ID: "cmd", Phase: control.Ready}}
	j.Attempts = []*control.Attempt{a}
	redacted()
	a.Main.Phase = control.Granted
	spec := view().State.Jobs["test"].Spec
	if spec.Commands.Start != "private-script" || spec.Commands.Finalize == "private-finalize" || spec.Description != "" {
		t.Fatal(spec)
	}
	a.Main.Phase = control.Running
	redacted()
	if j.Spec.Description != "private-notes" {
		t.Fatal("worker redaction changed the original job")
	}
}

func TestWorkerCannotGrantOrReleaseOtherJobs(t *testing.T) {
	a := &control.Attempt{ID: "one", Node: "rented", Main: control.Command{ID: "cmd", Kind: "start", Phase: control.Ready, Owner: "lease"}}
	j := &control.Job{ID: "test", Revision: 2, Attempts: []*control.Attempt{a}}
	st := &control.State{Jobs: map[string]*control.Job{"test": j}}
	evidence := attemptEvidence{Job: j.ID, Revision: 2, Attempt: a.ID, Released: true}
	if recordEvidence(st, "rented", "lease", evidence) == nil || a.Released {
		t.Fatal("released live command")
	}
	evidence.Released = false
	for _, phase := range []control.Phase{control.Granted, control.Running, control.Exited} {
		evidence.Reports = []control.Report{{Attempt: a.ID, Command: "cmd", Owner: "lease", Phase: phase}}
		if recordEvidence(st, "rented", "lease", evidence) == nil || a.Main.Phase != control.Ready {
			t.Fatal("ungrounded transition", phase)
		}
	}
	a.Main.Phase = control.Granted
	evidence.Released = true
	if err := recordEvidence(st, "other", "lease", evidence); err != nil || a.Released || j.Started {
		t.Fatal("foreign execution report", err)
	}
	if err := recordEvidence(st, "rented", "lease", evidence); err != nil || !a.Released || j.Result != control.Succeeded {
		t.Fatal("valid exit", err)
	}
	if err := recordEvidence(st, "rented", "lease", evidence); err != nil || len(j.Attempts) != 1 {
		t.Fatal("duplicate response", err)
	}
}

func TestWorkerSessionAndSampleValidation(t *testing.T) {
	st := &control.State{}
	f := control.Fleet{"rented": {Session: "original"}}
	p := workerPoll{Facts: control.Facts{Session: "new", Hardware: scheduler.Node{ID: "rented", Unavailable: "warming up"}}}
	if applyPoll(st, "rented", f, p) == nil {
		t.Fatal("stole a live session")
	}
	if applyPoll(st, "other", f, p) == nil {
		t.Fatal("wrong node")
	}
	delete(f, "rented")
	p.Facts.Hardware.Allocations = scheduler.Allocations{}
	if applyPoll(st, "rented", f, p) == nil {
		t.Fatal("worker injected an allocation")
	}
	p.Facts.Hardware.Allocations = nil
	for _, report := range []map[string]control.RuntimeStatus{
		{},
		{"unrecognized": {Status: control.RuntimeAvailable}},
		{"native": {Status: "maybe"}},
		{"venv": {Status: control.RuntimeAvailable, Backend: "../other"}},
		{"docker": {Status: control.RuntimeUnavailable, Reason: "fake\nreport"}},
		{"docker": {Status: control.RuntimeUnavailable, Reason: strings.Repeat("x", 513)}},
	} {
		p.Facts.Runtimes = report
		if applyPoll(st, "rented", f, p) == nil || len(f) != 0 {
			t.Fatalf("accepted malformed runtime report: %v", report)
		}
	}
	p.Facts.Runtimes = map[string]control.RuntimeStatus{
		"native": {Status: control.RuntimeAvailable, Backend: "unix"},
		"docker": {Status: control.RuntimeUnavailable, Reason: "Docker CLI or engine unavailable"},
	}
	if err := applyPoll(st, "rented", f, p); err != nil || !f["rented"].Ephemeral {
		t.Fatal(err)
	}
}

func TestWorkerPSSReportT06b(t *testing.T) {
	st, fleet := &control.State{}, control.Fleet{}
	node := scheduler.Node{
		ID: "worker", RAM: 62 * domain.GiB, GPUs: []domain.GPU{{UUID: "gpu", VRAM: 32 * domain.GiB}},
		External: scheduler.Usage{RAM: 15533453312, VRAM: map[string]domain.Bytes{"gpu": 6243221504}},
		Measured: map[string]scheduler.Usage{
			"a": {RAMStatus: scheduler.RAMUnknown, VRAM: map[string]domain.Bytes{"gpu": 6243221504}},
			"b": {RAMStatus: scheduler.RAMPartial, RAMLowerBound: 4 * domain.MiB},
		},
	}
	p := workerPoll{Facts: control.Facts{Session: "lease", Hardware: node}}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var received workerPoll
	if err := json.Unmarshal(data, &received); err != nil {
		t.Fatal(err)
	}
	if err := applyPoll(st, "worker", fleet, received); err != nil {
		t.Fatal(err)
	}
	h := fleet["worker"].Hardware
	if h.Measured["a"].RAMStatus != scheduler.RAMUnknown || h.Measured["a"].VRAM["gpu"] != 6243221504 ||
		h.Measured["b"].RAMLowerBound != 4*domain.MiB || h.External.RAM != node.External.RAM {
		t.Fatal(h)
	}
	p.Facts.Hardware.Measured["a"] = scheduler.Usage{RAMStatus: scheduler.RAMUnknown, RAM: 10 * domain.GiB}
	if err := applyPoll(st, "worker", fleet, p); err == nil || fleet["worker"].Hardware.Measured["a"].RAM != 0 {
		t.Fatal("accepted an unknown sample with a claimed total")
	}
}
