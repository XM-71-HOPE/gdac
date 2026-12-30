package domain

import (
	"strings"
	"testing"
)

func TestPrereleasePrecedenceT87(t *testing.T) {
	order := []string{"0.0.0-0", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.2", "1.0.0-alpha.10", "1.0.0-alpha.18446744073709551616", "1.0.0-alpha.A", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1-01a", "2.0.0-release-candidate", "18446744073709551616.0.0"}
	for i, a := range order {
		if !ValidVersion(a) {
			t.Fatalf("invalid %q", a)
		}
		for j, b := range order {
			if c := CompareVersions(a, b); (c < 0) != (i < j) || (c == 0) != (i == j) {
				t.Fatalf("compare(%s,%s)=%d", a, b, c)
			}
		}
	}
	for _, invalid := range []string{"", "1.0", "1.0.0.0", "01.0.0", "1.0.0-", "1.0.0-rc.02", "1.0.0-a.", "1.0.0-.x", "1.0.0-a..x", "1.0.0-a_b", "1.0.0-a+build", "1.0.0+build", "1.0.0-汉", "1.x.0", "1.X.0", "1.0.*a", "1.0.0-al*", "1.0.0-**", "1.*", "*", ">=1.*.0", "1.0.*,<2.0.0", "1.0.0-*."} {
		r := PackageRequirement{"data", invalid}
		if ValidVersion(invalid) || r.Validate() == nil || r.Matches("1.0.0") {
			t.Fatalf("invalid constraint accepted %q", invalid)
		}
	}
}

func TestPrereleaseSelectorsT87(t *testing.T) {
	for _, tc := range []struct{ pattern, yes, no string }{
		{"1.*.0-alpha.*", "1.3.0-alpha.2 1.3.0-alpha.x 1.3.0-alpha.10", "1.3.0 1.3.0-alpha 1.3.0-alpha.2.extra 1.3.0-beta.x 1.3.1-alpha.2"},
		{"1.3.0-alpha.x", "1.3.0-alpha.x", "1.3.0-alpha.X 1.3.0-alpha.1"},
		{"*.*.*-*.x", "0.0.0-alpha.x 1.3.0-0.x", "1.3.0 1.3.0-x 1.3.0-a.b.x"},
		{"1.*.*", "1.2.0", "1.3.0-alpha.2 2.0.0"},
		{">=1.0.0, <2.0.0", "1.2.0 1.3.0", "1.3.0-alpha.10 2.0.0-rc.0"},
		{">=1.1.0-alpha.2, <2.0.0", "1.1.0-beta.1 1.2.0", "1.2.0-alpha.1 1.1.0-alpha.1 2.0.0"},
		{">=1.1.0-alpha.2, <2.0.0-rc.1", "1.1.0-beta.1 1.2.0 2.0.0-beta.1", "1.2.0-alpha.1 2.0.0-rc.1 2.0.0"},
	} {
		r := PackageRequirement{"data", tc.pattern}
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
		for want, set := range map[bool]string{true: tc.yes, false: tc.no} {
			for _, v := range strings.Fields(set) {
				if r.Matches(v) != want {
					t.Fatal(tc.pattern, v, want)
				}
			}
		}
	}
}

func TestPrereleaseSelfDependencyT87(t *testing.T) {
	const v = "1.3.0-alpha.x"
	for _, selector := range []string{v, "==" + v, ">=" + v + ", <=" + v, "1.*.0-alpha.*", ">=1.0.0, <2.0.0"} {
		for _, env := range []bool{false, true} {
			s := Spec{Name: "test", Commands: Commands{Start: "true"}, Publish: map[string]string{"pkg@" + v: "out"}}
			s.Requires.RAM = GiB
			if env {
				s.Environment.Package = "pkg@" + selector
			} else {
				s.Requires.Packages = map[string]PackageRequirement{"data": {"pkg", selector}}
			}
			err := s.Validate()
			if (err != nil) != strings.Contains(selector, v) {
				t.Fatal(selector, env, err)
			}
		}
	}
	for _, ref := range []string{"pkg@1.*.0-alpha.*", "pkg@1.x.0", "pkg@1.2.0+build", "pkg@>=1.2.0"} {
		if ValidateOutput(ref, "data") == nil {
			t.Fatal(ref)
		}
	}
}
