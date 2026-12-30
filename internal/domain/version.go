package domain

import (
	"cmp"
	"fmt"
	"strings"

	"gdac/internal/identity"
)

func PackageName(s string) bool {
	for part := range strings.SplitSeq(s, "/") {
		if !identity.ValidName(part) {
			return false
		}
	}
	return true
}

// Keep decimal fields as strings. SemVer has no integer width limit.
type packageVersion struct {
	base [3]string
	pre  []string
}

func numeric(id string) bool {
	return id != "" && strings.Trim(id, "0123456789") == ""
}

func parseVersion(s string, pattern bool) (packageVersion, bool) {
	var v packageVersion
	base, pre, hasPre := strings.Cut(s, "-")
	for i := range v.base {
		field, rest, more := strings.Cut(base, ".")
		if more != (i < 2) || !(pattern && field == "*") && (!numeric(field) || len(field) > 1 && field[0] == '0') {
			return v, false
		}
		v.base[i] = field
		base = rest
	}
	if hasPre {
		for id := range strings.SplitSeq(pre, ".") {
			if id == "" || len(id) > 1 && id[0] == '0' && numeric(id) {
				return v, false
			}
			if !(pattern && id == "*") {
				for _, c := range id {
					if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
						return v, false
					}
				}
			}
			v.pre = append(v.pre, id)
		}
	}
	return v, true
}

func ValidVersion(s string) bool { _, ok := parseVersion(s, false); return ok }

func compareNumeric(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}

func (x packageVersion) compare(y packageVersion) int {
	for i, field := range x.base {
		if c := compareNumeric(field, y.base[i]); c != 0 {
			return c
		}
	}
	if len(x.pre) == 0 || len(y.pre) == 0 {
		return cmp.Compare(len(y.pre), len(x.pre))
	}
	for i := range min(len(x.pre), len(y.pre)) {
		a, b := x.pre[i], y.pre[i]
		if a == b {
			continue
		}
		switch an, bn := numeric(a), numeric(b); {
		case an && bn:
			return compareNumeric(a, b)
		case an:
			return -1
		case bn:
			return 1
		default:
			return cmp.Compare(a, b)
		}
	}
	return cmp.Compare(len(x.pre), len(y.pre))
}

func CompareVersions(a, b string) int {
	x, _ := parseVersion(a, false)
	y, _ := parseVersion(b, false)
	return x.compare(y)
}

func (x packageVersion) matchesPattern(p packageVersion) bool {
	if len(x.pre) != len(p.pre) {
		return false
	}
	for i, id := range p.base {
		if id != "*" && id != x.base[i] {
			return false
		}
	}
	for i, id := range p.pre {
		if id != "*" && id != x.pre[i] {
			return false
		}
	}
	return true
}

func constraint(s string) (string, string) {
	s = strings.TrimSpace(s)
	for _, op := range []string{"==", ">=", "<=", ">", "<"} {
		if v, ok := strings.CutPrefix(s, op); ok {
			return op, strings.TrimSpace(v)
		}
	}
	return "==", s
}

func (r PackageRequirement) Validate() error {
	_, err := r.evaluate(packageVersion{})
	return err
}

func (r PackageRequirement) Matches(v string) bool {
	x, ok := parseVersion(v, false)
	if !ok {
		return false
	}
	match, err := r.evaluate(x)
	return err == nil && match
}

// A pattern stands alone. In a range, a prerelease comparator opts in
// only its own base triple, and every comparison still has to pass.
func (r PackageRequirement) evaluate(x packageVersion) (bool, error) {
	if !PackageName(r.Name) {
		return false, fmt.Errorf("invalid package name %q", r.Name)
	}
	if strings.Contains(r.Version, "*") {
		p, ok := parseVersion(strings.TrimSpace(r.Version), true)
		if !ok {
			return false, fmt.Errorf("invalid version pattern %q", r.Version)
		}
		return x.matchesPattern(p), nil
	}
	eligible, match := len(x.pre) == 0, true
	for part := range strings.SplitSeq(r.Version, ",") {
		op, want := constraint(part)
		y, ok := parseVersion(want, false)
		if !ok {
			return false, fmt.Errorf("invalid version constraint %q", part)
		}
		if len(y.pre) > 0 && x.base == y.base {
			eligible = true
		}
		c := x.compare(y)
		if op == "==" && c != 0 || op == ">=" && c < 0 || op == "<=" && c > 0 || op == ">" && c <= 0 || op == "<" && c >= 0 {
			match = false
		}
	}
	return eligible && match, nil
}

// A range that merely includes the output may also resolve another input.
func (r PackageRequirement) requiresExactly(v string) bool {
	if !r.Matches(v) {
		return false
	}
	var lower, upper bool
	for part := range strings.SplitSeq(r.Version, ",") {
		op, value := constraint(part)
		if value != v {
			continue
		}
		switch op {
		case "==":
			return true
		case ">=":
			lower = true
		case "<=":
			upper = true
		}
	}
	return lower && upper
}
