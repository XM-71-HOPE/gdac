package domain

import (
	"cmp"
	"fmt"
	"strconv"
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

// Package versions are numeric major.minor.patch triples. Unsupported
// syntax must not widen a user's requirement.
func version(s string) ([3]uint64, bool) {
	var v [3]uint64
	x := strings.Split(s, ".")
	if len(x) != 3 {
		return v, false
	}
	for i, p := range x {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil || (len(p) > 1 && p[0] == '0') {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func ValidVersion(s string) bool { _, ok := version(s); return ok }

func CompareVersions(a, b string) int {
	x, _ := version(a)
	y, _ := version(b)
	return cmp.Or(cmp.Compare(x[0], y[0]), cmp.Compare(x[1], y[1]), cmp.Compare(x[2], y[2]))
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
	if !PackageName(r.Name) {
		return fmt.Errorf("invalid package name %q", r.Name)
	}
	for part := range strings.SplitSeq(r.Version, ",") {
		if _, v := constraint(part); !ValidVersion(v) {
			return fmt.Errorf("invalid version constraint %q", part)
		}
	}
	return nil
}

func (r PackageRequirement) Matches(v string) bool {
	if !ValidVersion(v) || r.Validate() != nil {
		return false
	}
	for part := range strings.SplitSeq(r.Version, ",") {
		op, want := constraint(part)
		c := CompareVersions(v, want)
		if op == "==" && c != 0 || op == ">=" && c < 0 || op == "<=" && c > 0 || op == ">" && c <= 0 || op == "<" && c >= 0 {
			return false
		}
	}
	return true
}
