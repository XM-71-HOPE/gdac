package daemon

import (
	"math"
	"testing"

	"gdac/internal/diagnostic"
)

func TestStorageLimitAccountingT88(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct {
		used, limit, extra int64
		reject             bool
	}{
		{190 * gib, 200 * gib, 20 * gib, true},
		{190 * gib, 200 * gib, 10 * gib, false},
		{190 * gib, 180 * gib, 0, false},
		{190 * gib, 180 * gib, 1, true},
		{190 * gib, 0, 20 * gib, false},
		{1, math.MaxInt64, math.MaxInt64, true},
	} {
		err := checkStorageLimit("node", tc.used, tc.limit, tc.extra)
		if (err != nil) != tc.reject || tc.reject && diagnostic.Code(err, "") != "storage_limit_exceeded" {
			t.Fatal(tc, err)
		}
	}
}
