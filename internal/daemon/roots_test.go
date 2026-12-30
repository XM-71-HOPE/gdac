package daemon

import (
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
)

func TestWithdrawRootFencesRemoteReceipts(t *testing.T) {
	for _, kind := range []string{"link", "verify"} {
		for _, complete := range []bool{false, true} {
			op := &control.StorageOperation{ID: "abc", Session: "boot", Kind: kind, Path: "/data/model"}
			st := &control.State{Storage: map[string]*control.StorageOperation{"host": op}}
			if complete {
				observeStorage(st, "host", "boot", &control.StorageReport{ID: op.ID, Digest: strings.Repeat("a", 64)})
			}
			req := api.WithdrawRoot{Node: "host", Path: "/data", Remaining: config.PackageRoots{{Path: "/data/model"}}}
			if !rootImpact(st, req).Applied || st.Storage["host"] == nil {
				t.Fatal("still covered")
			}
			req.Remaining = nil
			if !rootImpact(st, req).Applied || st.Storage["host"] != nil {
				t.Fatal("stale receipt", kind, complete)
			}
		}
	}
}
