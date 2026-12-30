package control

import (
	"strings"
	"testing"

	"gdac/internal/domain"
)

func TestPrereleaseSelectionAndRecoveryT87a(t *testing.T) {
	s, j := newState(t)
	f := Fleet{"n": fixture("n", j)}
	register := func(v, hash string) {
		t.Helper()
		for _, name := range []string{"pkg", "env/python"} {
			if err := s.Catalog.Register("n", name+"@"+v, strings.Repeat(hash, 64), 4, Replica{Origin: "import"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	register("1.3.0-alpha.2", "a")
	register("1.3.0-alpha.10", "b")
	register("1.2.0", "c")
	for _, tc := range []struct{ pattern, want string }{{"1.*.*", "1.2.0"}, {">=1.0.0, <2.0.0", "1.2.0"}, {"1.*.0-alpha.*", "1.3.0-alpha.10"}} {
		j.Spec.Environment.Package = "env/python@" + tc.pattern
		j.Spec.Requires.Packages = map[string]domain.PackageRequirement{"data": {Name: "pkg", Version: tc.pattern}}
		if err := j.Spec.Validate(); err != nil {
			t.Fatal(err)
		}
		pre := s.PreflightNode(j, "n", f)
		choices, _, err := s.Catalog.Resolve(j, "n", false, f)
		for _, alias := range []string{"gdac-environment", "data"} {
			if err != nil || pre.Result != "ready" || pre.Inputs[alias].Version != tc.want || choices[alias].Version != tc.want {
				t.Fatal(tc, err, pre, choices)
			}
		}
		j.Inputs = choices
	}
	j.Started = true
	s = reload(t, s)
	j = s.Jobs[j.ID]
	register("1.3.0-alpha.11", "d")
	choices, _, err := s.Catalog.Resolve(j, "n", true, f)
	if err != nil || len(choices) != 2 {
		t.Fatal(err, choices)
	}
	for _, p := range choices {
		if p.Version != "1.3.0-alpha.10" || p.Digest != strings.Repeat("b", 64) {
			t.Fatal(p)
		}
	}
	delete(s.Catalog.Versions, "pkg@1.3.0-alpha.10")
	if _, _, err := s.Catalog.Resolve(j, "n", true, f); err == nil {
		t.Fatal("replaced a missing locked input")
	}
}
