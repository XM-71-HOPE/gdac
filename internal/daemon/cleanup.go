package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/identity"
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
	if j.Started && j.Latest() != nil && (j.Instance != id || j.Latest().Node != node) {
		return ""
	}
	return "still eligible for execution"
}

type gcProof struct {
	Reason string
	Used   bool
}
type gcSnapshot struct {
	Proof  map[string]gcProof
	Policy control.NodePolicy
}

// A Worker receives eligibility for local instance IDs only, never a
// dump of past jobs. Unknown records provide no authority to delete.
func cleanupEvidence(st *control.State, node string, instances map[string]string) gcSnapshot {
	v := gcSnapshot{map[string]gcProof{}, st.NodePolicies[node]}
	for id, job := range instances {
		j := st.Jobs[job]
		p := gcProof{Reason: instanceReason(j, node, id)}
		if j != nil {
			for _, a := range j.Attempts {
				if a.Instance == id && a.Node == node && a.Main.Begun() {
					p.Used = true
				}
			}
			if j.Started && j.Instance == id && j.Latest() != nil && j.Latest().Node == node {
				p.Used = true
			}
		}
		v.Proof[id] = p
	}
	return v
}

func isInstanceAction(kind string) bool {
	return kind == "gc" || kind == "instance-pin" || kind == "instance-unpin"
}

func (s *server) instanceAction(ctx context.Context, kind, id string, apply bool) ([]api.Cleanup, error) {
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	if kind == "gc" {
		return s.collectInstances(ctx, apply, false, time.Now)
	}
	if !identity.ValidName(id) {
		return nil, errors.New("invalid instance ID")
	}
	dir := filepath.Join(s.executor.Backend.Root, "instances", id)
	var inst runtime.Instance
	if err := local.Read(filepath.Join(dir, "instance"), &inst); err != nil || inst.ID != id {
		return nil, errors.New("unknown instance")
	}
	pin := kind == "instance-pin"
	if err := local.Write(filepath.Join(dir, "pinned"), pin); err != nil {
		return nil, err
	}
	return []api.Cleanup{{Ref: id, Reason: fmt.Sprintf("pinned: %t", pin)}}, nil
}

func (s *server) automaticCleanup(parent context.Context) {
	if !s.gcMu.TryLock() {
		return
	}
	defer s.gcMu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 50*time.Second)
	defer cancel()
	if _, err := s.collectInstances(ctx, true, true, time.Now); err != nil && ctx.Err() == nil {
		log.Printf("instance cleanup: %v", err)
	}
}

// Keep both directions bounded. Each new batch renews the evidence and
// policy before any destructive work. A page fits the worker's 64 KiB receipt
// even with maximum-length IDs and a failure on every row.
const gcBatch = 64
const gcPage = 192

func (s *server) collectInstances(ctx context.Context, apply, automatic bool, clock func() time.Time) ([]api.Cleanup, error) {
	rows, _, err := s.collectPage(ctx, apply, automatic, clock, "", false, s.gcEvidence)
	return rows, err
}

func (s *server) gcEvidence(ctx context.Context, instances map[string]string) (gcSnapshot, error) {
	if s.worker != nil {
		var view gcSnapshot
		err := s.worker.Call(ctx, "", "/v1/worker/instances", instances, &view)
		return view, err
	}
	st, _, err := s.state(ctx)
	if err != nil {
		return gcSnapshot{}, err
	}
	return cleanupEvidence(st, s.cfg.ID, instances), nil
}

func (s *server) collectPage(ctx context.Context, apply, automatic bool, clock func() time.Time, after string, paged bool, evidence func(context.Context, map[string]string) (gcSnapshot, error)) ([]api.Cleanup, string, error) {
	dir := filepath.Join(s.executor.Backend.Root, "instances")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []api.Cleanup{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool { return !e.IsDir() || !identity.ValidName(e.Name()) || e.Name() <= after })
	next := ""
	if paged && len(entries) > gcPage {
		entries = entries[:gcPage]
		next = entries[len(entries)-1].Name()
	}
	rows := []api.Cleanup{}
	for batch := range slices.Chunk(entries, gcBatch) {
		if err := ctx.Err(); err != nil {
			return rows, "", err
		}
		instances := map[string]string{}
		for _, e := range batch {
			var i runtime.Instance
			if local.Read(filepath.Join(dir, e.Name(), "instance"), &i) == nil && i.ID == e.Name() && identity.ValidName(i.Job) {
				instances[i.ID] = i.Job
			}
		}
		view, err := evidence(ctx, instances)
		if err != nil {
			return rows, "", err
		}
		if automatic && !view.Policy.AutomaticGC() {
			return rows, "", nil
		}
		now := clock()

		for _, e := range batch {
			if err := ctx.Err(); err != nil {
				return rows, "", err
			}
			id := e.Name()
			row := api.Cleanup{Ref: id, Reason: "incomplete or unverified instance"}
			if proof, ok := view.Proof[id]; ok && instances[id] != "" {
				row.Reason = eligibility(filepath.Join(dir, id), proof, automatic, view.Policy.Retention(), now)
				if row.Reason == "" {
					row.Reason = "eligible"
					if apply {
						if err := s.executor.Backend.DestroyInstance(id, instances[id]); err != nil {
							row.Reason = "cleanup failed: " + err.Error()
							if body, _ := json.Marshal(row.Reason); len(body) > 128 {
								row.Reason = "cleanup failed, inspect node"
							}
						} else {
							row.Reason = "removed instance"
						}
					}
				}
			}
			rows = append(rows, row)
		}
	}
	return rows, next, nil
}

// Only automatic collection starts the clock. Manual previews are read-only.
func eligibility(dir string, proof gcProof, automatic bool, retention time.Duration, now time.Time) string {
	var pinned bool
	if err := local.Read(filepath.Join(dir, "pinned"), &pinned); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "unknown pin status"
	}
	if pinned {
		return "pinned"
	}
	if proof.Reason != "" {
		return proof.Reason
	}
	if !automatic || !proof.Used {
		return ""
	}
	if retention <= 0 {
		return "invalid retention policy"
	}
	path := filepath.Join(dir, "eligible_at")
	var at time.Time
	if err := local.Read(path, &at); errors.Is(err, os.ErrNotExist) {
		at = now
		if err := local.Write(path, at); err != nil {
			return "cannot persist retention start"
		}
	} else if err != nil || at.IsZero() {
		return "unknown retention start"
	}
	if now.Before(at.Add(retention)) {
		return "within retention period"
	}
	return ""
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
