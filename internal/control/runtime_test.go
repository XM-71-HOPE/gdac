package control

import (
	"slices"
	"strings"
	"testing"

	"gdac/internal/domain"
)

func TestRuntimeEligibilityT08T81(t *testing.T) {
	s, first := newState(t)
	first.Spec.Requires.GPU.VRAM = 16 * domain.GiB
	v := first.Spec
	v.Environment.Runtime = "venv"
	second := enqueue(t, s, v, "second")
	n := fixture("n", first, second)
	n.Runtimes = map[string]RuntimeStatus{"venv": {Status: RuntimeAvailable}}
	f := Fleet{"n": n}
	for _, status := range []string{"", RuntimeUnavailable, RuntimeUnconfigured, "unknown"} {
		if status != "" {
			n.Runtimes["native"] = RuntimeStatus{Status: status, Reason: "probe failed"}
		}
		check := s.PreflightNode(first, "n", f)
		if check.Code != "runtime_unavailable" || check.Result != "blocked" || !strings.Contains(check.Reason, "native") {
			t.Fatal(status, check)
		}
		if status != "" && !strings.Contains(check.Reason, "probe failed") {
			t.Fatal(check)
		}
		if order := s.PreparationOrder("n", f); !slices.Equal(order, []string{second.ID}) {
			t.Fatalf("disabled runtime consumed preparation or lookahead slots: %v", order)
		}
		plan, err := s.Preview(f)
		if err != nil || len(plan.Dispatches) != 1 || plan.Dispatches[0].Job != second.ID || plan.Waiting[first.ID] != "n: "+check.Reason {
			t.Fatal(plan, err)
		}
	}
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeAvailable, Backend: "unix"}
	if check := s.PreflightNode(first, "n", f); check.Result != "ready" {
		t.Fatal(check)
	}
	if first.Latest() != nil || second.Latest() != nil || first.Rejected != nil {
		t.Fatal("check or preview changed a job")
	}
	round(t, s, f)
	if first.Latest() == nil || second.Latest() != nil {
		t.Fatal("a new positive probe should restore the original queue order")
	}
}

func TestRuntimeTransferT22(t *testing.T) {
	s, f, j := catalogSetup(t)
	n := f["A"]
	n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeUnavailable}}
	f["A"] = n
	source := f["B"]
	source.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeUnavailable}}
	f["B"] = source
	if check := s.PreflightNode(j, "A", f); check.Code != "runtime_unavailable" {
		t.Fatal(check)
	}
	round(t, s, f)
	if len(s.Catalog.Transfers) != 0 || j.Rejected != nil {
		t.Fatal("allocated a transfer or rejected a temporarily unavailable destination")
	}
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeAvailable}
	round(t, s, f)
	if len(s.Catalog.Transfers) != 1 {
		t.Fatal("runtime failure must not disable a source")
	}
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeUnavailable}
	round(t, s, f)
	if tr := s.Catalog.Transfers["transfer-1"]; tr == nil || tr.Done || tr.Source != "B" || tr.Target != "A" {
		t.Fatal("interrupted a previously started transfer")
	}
}

func TestPackageRuntimeT08T81(t *testing.T) {
	s, j := newState(t)
	j.Spec.Environment.Package = "env/train@>=1.0.0"
	n := fixture("n")
	n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeUnavailable}, "venv": {Status: RuntimeAvailable}}
	f := Fleet{"n": n}
	register := func(ref, digest string) map[string]Input {
		if err := s.Catalog.Register("n", ref, strings.Repeat(digest, 64), 10, Replica{Origin: "import"}); err != nil {
			t.Fatal(err)
		}
		return map[string]Input{"gdac-environment": s.Catalog.Versions[ref].Input}
	}
	inputs := register("env/train@1.0.0", "a")
	if !slices.Contains(s.PreparationOrder("n", f), j.ID) {
		t.Fatal("assumed an unresolved environment needed Native")
	}
	n.Prepared[j.ID] = Preparation{Instance: "incomplete", Inputs: inputs}
	round(t, s, f)
	if j.Latest() != nil {
		t.Fatal("assigned a package environment without confirming the resolved runtime")
	}
	n.Prepared[j.ID] = Preparation{Instance: "old", Inputs: inputs, Runtime: "native"}
	if len(s.PreparationOrder("n", f)) != 0 || s.PreflightNode(j, "n", f).Code != "runtime_unavailable" {
		t.Fatal("ignored a known package runtime")
	}
	round(t, s, f)
	if j.Latest() != nil {
		t.Fatal("dispatched cached environment on unavailable runtime")
	}
	inputs = register("env/train@1.1.0", "b")
	if !slices.Contains(s.PreparationOrder("n", f), j.ID) {
		t.Fatal("obsolete preparation blocked a new version")
	}
	n.Prepared[j.ID] = Preparation{Instance: "new", Inputs: inputs, Runtime: "venv"}
	round(t, s, f)
	s = reload(t, s)
	j = s.Jobs[j.ID]
	if j.Latest() == nil || j.Latest().Runtime != "venv" {
		t.Fatal("missing resolved runtime")
	}
	confirm(t, j, &j.Latest().Main, Ready, 0)
	delete(n.Prepared, j.ID)
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeAvailable}
	n.Runtimes["venv"] = RuntimeStatus{Status: RuntimeUnavailable}
	round(t, s, f)
	if j.Latest().Main.Phase != Sealed || j.Allocation == nil || j.Rejected != nil {
		t.Fatal("ignored the pinned runtime or released the job before verification")
	}
}

func TestRuntimeGrantT15T64(t *testing.T) {
	s, j := newState(t)
	j.Spec.Commands.Finalize = "finish"
	n := fixture("n", j)
	n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeAvailable}}
	f := Fleet{"n": n}
	round(t, s, f)
	a := j.Latest()
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeUnavailable}
	round(t, s, f)
	if a.Main.Phase != Sealed || j.Allocation == nil || j.Result != "" || j.Rejected != nil {
		t.Fatal("temporary loss of a runtime should withdraw a pending start")
	}
	a.Released = true
	round(t, s, f)
	if j.Allocation != nil || j.Latest() != a {
		t.Fatal("retry before availability was restored")
	}
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeAvailable}
	round(t, s, f)
	a = j.Latest()
	confirm(t, j, &a.Main, Ready, 0)
	round(t, s, f)
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeUnavailable}
	round(t, s, f)
	if a.Main.Phase != Granted || j.Allocation == nil {
		t.Fatal("an existing grant was invalidated")
	}
	confirm(t, j, &a.Main, Running, 0)
	round(t, s, f)
	if j.Status() != "running" || a.Stop() != nil || j.Allocation == nil {
		t.Fatal("running command was disturbed")
	}
	confirm(t, j, &a.Main, Exited, 0)
	confirm(t, j, a.Finalize, Ready, 0)
	round(t, s, f)
	if a.Finalize.Phase != Granted {
		t.Fatal("failed to grant the existing session's hook")
	}
}

func TestRuntimeDuringHandoffT86(t *testing.T) {
	s, f, owner := training(t, 8)
	receiver := handoffJob(t, s, f, "image", 16, 8, 10)
	receiver.Spec.Environment.Runtime = "venv"
	n := f["n"]
	n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeAvailable}, "venv": {Status: RuntimeAvailable}}
	f["n"] = n
	round(t, s, f)
	stop := owner.Latest().Stop()
	confirm(t, owner, stop, Ready, 0)
	n.Runtimes["venv"] = RuntimeStatus{Status: RuntimeUnavailable}
	if slices.Contains(s.PreparationOrder("n", f), receiver.ID) {
		t.Fatal("handoff receiver recheck ignored runtime failure")
	}
	round(t, s, f)
	if stop.Phase != Sealed || receiver.Latest() != nil || owner.Allocation == nil {
		t.Fatal("an unavailable receiver should not cause a new interrupt")
	}
}

func TestRuntimeRecoveryT20T61(t *testing.T) {
	s, f, j := training(t, 8)
	n := f["n"]
	n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeUnavailable}}
	f["n"] = n
	j.interrupt("preempt")
	start(t, s, j, j.Latest().Stop())
	finishInterruption(t, j)
	round(t, s, f)
	if j.Status() != "preempted" || j.Allocation == nil {
		t.Fatal("lost the recovery claim")
	}
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeAvailable}
	round(t, s, f)
	a := j.Latest()
	if a.Main.Kind != "resume" {
		t.Fatal("did not retry recovery")
	}
	confirm(t, j, &a.Main, Ready, 0)
	n.Runtimes["native"] = RuntimeStatus{Status: RuntimeUnavailable}
	round(t, s, f)
	if a.Main.Phase != Sealed || a.Interrupted != "preempt" || j.Allocation == nil {
		t.Fatal("preempted recovery failed instead of waiting")
	}
	a.Released = true
	round(t, s, f)
	if j.Status() != "preempted" || j.Allocation == nil || j.Result != "" {
		t.Fatal("recovery claim lost after verified release")
	}
}

func TestRuntimeBoundRecoveryT92(t *testing.T) {
	for _, reason := range []string{"preempt", "pause"} {
		t.Run(reason, func(t *testing.T) {
			s, f, j := training(t, 8)
			if reason == "preempt" {
				j.interrupt(reason)
			} else {
				action(t, s, j, "pause")
			}
			start(t, s, j, j.Latest().Stop())
			finishInterruption(t, j)
			n := f["n"]
			n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeAvailable, Backend: "unix"}}
			f["n"] = n
			p := n.Prepared[j.ID]
			p.Problem = InstanceUnavailable
			n.Prepared[j.ID] = p
			round(t, s, f)
			if reason == "pause" {
				action(t, s, j, "resume")
			}
			s = reload(t, s)
			j = s.Jobs[j.ID]
			last := j.Latest()
			round(t, s, f)
			if j.Latest() != last || j.Result != "" || j.Rejected != nil || (j.Allocation != nil) != (reason == "preempt") {
				t.Fatal("backend change disturbed suspension", j)
			}
			if result := s.PreflightNode(j, "n", f); result.Code != "runtime_unavailable" || result.Reason != InstanceUnavailable {
				t.Fatal(result)
			}
			n.Runtimes["native"] = RuntimeStatus{Status: RuntimeAvailable, Backend: "bubblewrap"}
			p.Problem = ""
			n.Prepared[j.ID] = p
			round(t, s, f)
			a := j.Latest()
			if a == last || a.Instance != p.Instance || a.Main.Kind != "resume" {
				t.Fatal("did not recover original instance", a)
			}
			confirm(t, j, &a.Main, Ready, 0)
			p.Problem = InstanceUnavailable
			n.Prepared[j.ID] = p
			round(t, s, f)
			if a.Main.Phase != Sealed || a.Interrupted != reason || j.Result != "" || j.Allocation == nil {
				t.Fatal("pending resume should be withdrawn, not failed or released", j)
			}
			a.Released = true
			round(t, s, f)
			if (j.Allocation != nil) != (reason == "preempt") || j.Latest() != a {
				t.Fatal("unexpected claim following release", j)
			}
			p.Problem = ""
			n.Prepared[j.ID] = p
			round(t, s, f)
			a = j.Latest()
			start(t, s, j, &a.Main)
			p.Problem = InstanceUnavailable
			n.Prepared[j.ID] = p
			round(t, s, f)
			if j.Status() != "running" || j.Allocation == nil || a.Stop() != nil {
				t.Fatal("running attempt disturbed", j)
			}
		})
	}
}

func TestRuntimeBoundPregrantT92(t *testing.T) {
	s, j := newState(t)
	n := fixture("n", j)
	n.Runtimes = map[string]RuntimeStatus{"native": {Status: RuntimeAvailable, Backend: "unix"}}
	f := Fleet{"n": n}
	p := n.Prepared[j.ID]
	p.Problem = InstanceUnavailable
	n.Prepared[j.ID] = p
	round(t, s, f)
	if j.Latest() != nil || j.Rejected != nil || len(s.PreparationOrder("n", f)) != 0 {
		t.Fatal("cached instance was treated as usable or rejected")
	}
	p.Problem = ""
	n.Prepared[j.ID] = p
	round(t, s, f)
	a := j.Latest()
	confirm(t, j, &a.Main, Ready, 0)
	p.Problem = InstanceUnavailable
	n.Prepared[j.ID] = p
	a.Uncertain = "unresolved"
	round(t, s, f)
	if a.Main.Phase != Ready || j.Allocation == nil || a.Uncertain == "" {
		t.Fatal("changed unknown attempt")
	}
	a.Uncertain = ""
	p.Problem = ""
	n.Prepared[j.ID] = p
	round(t, s, f)
	p.Problem = InstanceUnavailable
	n.Prepared[j.ID] = p
	round(t, s, f)
	if a.Main.Phase != Granted || j.Allocation == nil {
		t.Fatal("withdrew an approved command")
	}
}
