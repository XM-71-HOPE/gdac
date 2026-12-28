package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/local"
	"gdac/internal/packages"
	"gdac/internal/runtime"
)

// Safe candidates are monotone. No future grant for the same job can reuse
// this instance after a different instance is adopted or the job is closed.
func instanceReason(j *control.Job, node, id string) string {
	if j == nil {
		return "unknown job"
	}
	for _, a := range j.Attempts {
		if a.Node == node && a.Instance == id && (!a.Released || a.Uncertain != "" || !a.AllDone()) {
			return "execution or release pending"
		}
	}
	if j.Result != "" && j.Allocation == nil && (j.Latest() == nil || j.Latest().Released) {
		return ""
	}
	if j.Started && (j.Instance != id || j.Latest().Node != node) {
		return ""
	}
	return "still eligible for execution"
}

func (s *server) collect(ctx context.Context, apply bool) ([]api.Cleanup, error) {
	// Enumerate before the linearizable read. A missing or incomplete
	// instance record never authorizes recursive deletion.
	dir := filepath.Join(s.executor.Backend.Root, "instances")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []api.Cleanup{}, nil
	}
	if err != nil {
		return nil, err
	}
	st, _, err := s.state(ctx)
	if err != nil {
		return nil, err
	}
	result := []api.Cleanup{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		row := api.Cleanup{Ref: e.Name(), Reason: "incomplete or unverified instance"}
		var i runtime.Instance
		if local.Read(filepath.Join(dir, e.Name(), "instance"), &i) == nil && i.ID == e.Name() {
			row.Reason = instanceReason(st.Jobs[i.Job], s.cfg.ID, i.ID)
			if row.Reason == "" {
				row.Reason = "eligible"
				if apply {
					if err := s.executor.Backend.DestroyInstance(i.ID, i.Job); err != nil {
						return result, err
					}
					row.Reason = "removed instance"
				}
			}
		}
		result = append(result, row)
	}
	return result, nil
}

// The daemon holds a process-wide file lock. A new boot can settle a
// replica removal interrupted by the preceding process without deleting
// anything else. A surviving but incomplete object is quarantined logically.
func (s *server) recoverCleanup(st *control.State) {
	// Keep only short-lived receipts. Never expire a pending authorization.
	cutoff := time.Now().Add(-time.Minute).Unix()
	for id, op := range st.Storage {
		if op.Result != nil && op.CompletedAt < cutoff {
			delete(st.Storage, id)
		}
	}
	for digest, p := range st.Catalog.Pruning {
		if p.Verifier == s.cfg.ID && p.Boot != s.boot && !deletionPending(st, p) {
			delete(st.Catalog.Pruning, digest)
			continue
		}
		if p.Target != s.cfg.ID || p.Boot == s.boot || !packages.DigestOK(digest) {
			continue
		}
		v := st.Catalog.Versions[p.Ref]
		if v == nil || v.Digest != digest {
			continue
		}
		if r, ok := v.Replicas[p.Target]; ok && r.Origin != "link" {
			path := s.storage.Path(digest)
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				delete(v.Replicas, p.Target)
			} else {
				// Recheck on the operator's next verify. Avoid a long scan
				// on the scheduling loop.
				r.RecordCheck(packages.Unknown, "interrupted cleanup, run verify")
				v.Replicas[p.Target] = r
			}
		}
		delete(st.Catalog.Pruning, digest)
	}
}
