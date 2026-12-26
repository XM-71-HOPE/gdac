package scheduler

import (
	"fmt"
	"math"
	"testing"

	"gdac/internal/domain"
)

// Independent oracle: walk all legal orders of returning the current leaves,
// and measure each group of jobs eligible to run together.
func leafSets(a Allocations, ids []string) []int {
	seen := map[int]bool{}
	var sets []int
	var visit func(int)
	visit = func(left int) {
		if seen[left] {
			return
		}
		seen[left] = true
		var ready int
		for i, id := range ids {
			if left&(1<<i) == 0 {
				continue
			}
			ok := true
			for _, wait := range a[id].WaitsFor {
				for j, target := range ids {
					if target == wait && left&(1<<j) != 0 {
						ok = false
					}
				}
			}
			if ok {
				ready |= 1 << i
			}
		}
		sets = append(sets, ready)
		for i := range ids {
			if ready&(1<<i) != 0 {
				visit(left ^ (1 << i))
			}
		}
	}
	visit((1 << len(ids)) - 1)
	return sets
}

func TestPeakAgainstAllReturnOrders(t *testing.T) {
	cases := 0
	for n := 1; n <= 5; n++ {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprint(i)
		}
		for mask := 0; mask < 1<<(n*(n-1)/2); mask++ {
			a := Allocations{}
			k := 0
			for i, id := range ids {
				v := Allocation{}
				for j := i + 1; j < n; j++ {
					if mask&(1<<k) != 0 {
						v.WaitsFor = append(v.WaitsFor, ids[j])
					}
					k++
				}
				a[id] = v
			}
			g, err := closure(a)
			if err != nil {
				t.Fatal(err)
			}
			sets := leafSets(a, ids)
			w := make([]domain.Bytes, n)
			var enumerate func(int)
			enumerate = func(i int) {
				if i < n {
					for _, v := range []domain.Bytes{0, 4 * domain.GiB, 9 * domain.GiB} {
						w[i] = v
						enumerate(i + 1)
					}
					return
				}
				cases++
				var want domain.Bytes
				for _, set := range sets {
					var s domain.Bytes
					for j, v := range w {
						if set&(1<<j) != 0 {
							s += v
						}
					}
					want = max(want, s)
				}
				if got, err := g.peak(w); err != nil || got != want {
					t.Fatalf("n=%d mask=%d weights=%v: got %v (%v), want %v", n, mask, w, got, err, want)
				}
			}
			enumerate(0)
		}
	}
	if cases != 254253 {
		t.Fatal(cases)
	}
}

func TestInvalidGraph(t *testing.T) {
	for _, a := range []Allocations{
		{"a": {WaitsFor: []string{"b"}}},
		{"a": {WaitsFor: []string{"b"}}, "b": {WaitsFor: []string{"a"}}},
		{"a": {WaitsFor: []string{"b", "b"}}, "b": {}},
	} {
		if _, err := closure(a); err == nil {
			t.Errorf("accepted invalid graph %v", a)
		}
	}
	if _, err := (graph{}).peak([]domain.Bytes{math.MaxInt64, 1}); err == nil {
		t.Fatal("accepted overflow")
	}
}

func TestReleaseSplicesAllPathsT34T36(t *testing.T) {
	original := Allocations{
		"a": {WaitsFor: []string{"b", "c"}}, "x": {WaitsFor: []string{"b"}},
		"b": {WaitsFor: []string{"c", "d"}}, "c": {WaitsFor: []string{"d", "e"}},
		"d": {}, "e": {},
	}
	for _, order := range [][]string{{"b", "c"}, {"c", "b"}} {
		a := original
		for _, id := range order {
			var err error
			a, err = a.Release(id)
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, id := range []string{"a", "x"} {
			if fmt.Sprint(a[id].WaitsFor) != "[d e]" {
				t.Fatalf("order %v: %s waits for %v", order, id, a[id].WaitsFor)
			}
		}
	}
	if len(original) != 6 || fmt.Sprint(original["a"].WaitsFor) != "[b c]" {
		t.Fatal("release mutated the input")
	}
}
