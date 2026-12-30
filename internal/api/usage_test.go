package api

import (
	"math"
	"testing"

	"gdac/internal/packages"
)

func TestStorageUsageBudgetT88(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct{ free, limit, available, over int64 }{
		{80, 200, 10, 0},
		{4, 200, 4, 0},
		{80, 190, 0, 0},
		{80, 180, 0, 10},
		{80, 0, 80, 0},
	} {
		u := packages.Usage{Used: 190 * gib, Free: tc.free * gib, Breakdown: map[string]int64{"packages": 190 * gib, "staging": 0, "environments": 0, "outputs": 0, "cache": 0, "other": 0}}
		r := NewStorageUsage("rent", u, tc.limit*gib)
		if !r.validFor("rent") || r.validFor("book") || r.Available != tc.available*gib || r.Over != tc.over*gib || (r.Limit == nil) != (tc.limit == 0) {
			t.Fatal(tc, r)
		}
	}
}

func TestStorageUsageInconsistentSnapshotT88a(t *testing.T) {
	for _, change := range []func(*StorageUsage){
		func(r *StorageUsage) { r.Limit = new(int64) },
		func(r *StorageUsage) { r.Available++ },
		func(r *StorageUsage) { r.Over++ },
		func(r *StorageUsage) { r.Free = -1 },
		func(r *StorageUsage) { r.Endpoint = "other" },
		func(r *StorageUsage) { r.Breakdown = nil },
		func(r *StorageUsage) { r.Breakdown["cache"] = -1 },
		func(r *StorageUsage) { r.Breakdown["other"] = math.MaxInt64 },
		func(r *StorageUsage) { delete(r.Breakdown, "outputs") },
	} {
		u := packages.Usage{Used: 3, Free: 10, Breakdown: map[string]int64{"packages": 3, "staging": 0, "environments": 0, "outputs": 0, "cache": 0, "other": 0}}
		r := NewStorageUsage("rent", u, 5)
		change(&r)
		if r.validFor("rent") {
			t.Fatal(r)
		}
	}
}
