package control

import (
	"strings"
	"testing"

	"gdac/internal/domain"
)

func TestPreflightAllInputsT08T14T22(t *testing.T) {
	s, f, j := catalogSetup(t)
	j.Spec.Environment.Package = "env/python@1.0.0"
	register := func(node, ref, char string) {
		t.Helper()
		if err := s.Catalog.Register(node, ref, strings.Repeat(char, 64), 100, Replica{Origin: "import"}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want, data, env string) {
		t.Helper()
		got := s.PreflightNode(j, "A", f)
		if got.Result != want || got.Inputs["data"].Code != data || got.Inputs["gdac-environment"].Code != env || len(s.Catalog.Transfers) != 0 || j.Allocation != nil || len(j.Inputs) != 0 {
			t.Fatalf("unexpected preflight: %+v", got)
		}
	}
	check("blocked", "transfer", "no_source")
	register("C", j.Spec.Environment.Package, "b")
	check("blocked", "transfer", "no_source")
	// The source needs a live session, not a GPU.
	f["C"] = Facts{Session: "source"}
	check("transferable", "transfer", "transfer")
	if _, err := s.CheckNode(j, f["A"].Hardware); err == nil {
		t.Fatal("remote inputs allowed for execution")
	}
	s.Catalog.NoAuto = map[string]bool{"env/python": true}
	check("blocked", "transfer", "package_disabled")
	register("A", "datasets/train@1.2.3", "c")
	register("A", j.Spec.Environment.Package, "b")
	target := f["A"]
	target.DeclineAuto = true
	f["A"] = target
	check("ready", "local", "local")
	if got := s.PreflightNode(j, "A", f).Inputs["data"]; got.Version != "1.2.3" || got.Source != "A" {
		t.Fatal(got)
	}
	s.Catalog.Versions["datasets/train@1.2.3"].Replicas["A"] = Replica{Invalid: "manifest mismatch"}
	check("blocked", "destination_disabled", "local")
	target.DeclineAuto = false
	f["A"] = target
	check("transferable", "transfer", "local")
	delete(f, "B")
	check("blocked", "no_source", "local")
}

func TestPreflightHardwareT08(t *testing.T) {
	s, j := newState(t)
	node := fixture("A")
	test := func(result, code string) {
		t.Helper()
		n := s.PreflightNode(j, "A", Fleet{"A": node})
		if n.Result != result || n.Code != code {
			t.Fatal(n)
		}
	}
	node.Hardware.Unavailable = "stale sample"
	test("unknown", "resource_unavailable")
	j.Spec.Requires.Node.ID = "elsewhere"
	test("blocked", "node_id")
	j.Spec.Requires.Node.ID = ""
	node.Hardware.Unavailable = ""
	j.Spec.Requires.GPU.Model = "unverified"
	test("unknown", "gpu_unverified")
	j.Spec.Requires.GPU.VRAM = 32 * domain.GiB
	test("blocked", "vram")
}
