package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/identity"
	"gdac/internal/packages"
)

// A non-voter can report results only for its own granted work. A transfer
// is acknowledged by its destination, never by its source.
type storageReports struct {
	TransferErrorCode       string                 `json:",omitempty"`
	Storage                 *control.StorageReport `json:",omitempty"`
	Transfer, TransferError string
}

func (p storageReports) apply(st *control.State, id, session string) bool {
	op := st.Storage[id]
	pending := op != nil && op.Result == nil
	observeStorage(st, id, session, p.Storage)
	if t := st.Catalog.Transfers[p.Transfer]; t != nil && !t.Done && t.Target == id {
		var err error
		if p.TransferError != "" {
			err = errors.New(safeStorageText(p.TransferError))
			if p.TransferErrorCode == limitExceeded {
				err = diagnostic.Wrap(limitExceeded, err)
			}
		}
		finishCopy(st, t, err)
		return true
	}
	return pending && op.Result != nil
}

// Only advance the pending batch after the voter acknowledged the last one.
func (s *server) remoteStorageTick(parent context.Context, reply remoteView) {
	s.pending = workerPoll{}
	s.storageTick(parent, reply.Storage)
	s.copyTick(parent, &reply.State)
	if s.finished != nil {
		s.pending.Transfer = s.finished.id
		if s.finished.err != nil {
			s.pending.TransferError = safeStorageText(s.finished.err.Error())
			s.pending.TransferErrorCode = diagnostic.Code(s.finished.err, "")
		}
	}
}

// One slot per non-voting node. The session fence and the operation ID make a lost
// poll response safe: the node reports the same result until acknowledged.
// A subsequent request can replace a completed receipt, never an active grant.
func (s *server) remoteOperation(ctx context.Context, node string, op *control.StorageOperation) (*control.StorageReport, error) {
	if op.ID == "" {
		op.ID = config.ID()
	}
	err := s.recordFor(ctx, node, func(st *control.State, f control.Fleet) error {
		n := f[node]
		if op.Session != "" && op.Session != n.Session {
			return errors.New("remote node offline or session changed")
		}
		if !n.StorageOps {
			return errors.New("update the node to support storage operations")
		}
		if old := st.Storage[node]; old != nil && old.Result == nil {
			return diagnostic.Errorf("storage_busy", "remote storage operation in progress")
		}
		if op.Kind == "delete" && !ownsCleanup(st, node, op) {
			return errors.New("cleanup ownership changed")
		}
		if st.Storage == nil {
			st.Storage = make(map[string]*control.StorageOperation)
		}
		op.Session = n.Session
		st.Storage[node] = op
		return nil
	})
	if err != nil {
		return nil, err
	}
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, diagnostic.Wrap("result_unknown", ctx.Err())
		case <-tick.C:
		}
		st, v, err := s.state(ctx)
		if err != nil {
			return nil, diagnostic.Wrap("result_unknown", err)
		}
		slot := st.Storage[node]
		if slot == nil || slot.ID != op.ID {
			return nil, diagnostic.Errorf("result_unknown", "remote node receipt replaced, check state before retrying")
		}
		if r := slot.Result; r != nil {
			if r.Error != "" {
				code := "worker_storage_failed"
				if v.Network.Nodes[node].Kind() == cluster.Entry {
					code = "entry_storage_failed"
				}
				if r.ErrorCode == limitExceeded && op.Kind == "import" {
					code = limitExceeded
				}
				return nil, diagnostic.Errorf(code, "node %s: %s", node, r.Error)
			}
			return r, nil
		}
		if _, ok := v.Active[node]; !ok {
			return nil, diagnostic.Errorf("result_unknown", "remote node disconnected, reconciliation pending")
		}
	}
}

func ownsCleanup(st *control.State, node string, op *control.StorageOperation) bool {
	lock := st.Catalog.Pruning[op.Digest]
	return lock.Verifier != "" && lock.ID == op.ID && lock.Target == node && lock.Ref == op.Ref
}

func safeStorageText(s string) string {
	if len(s) > 1024 {
		return "remote node diagnostic too long"
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
}

// No remote response can publish a version. Registration and verification
// require another authorized CAS by the requesting voter. Only a previously
// authorized delete can settle a cleanup lock during reconciliation.
func observeStorage(st *control.State, node, session string, r *control.StorageReport) {
	op := st.Storage[node]
	if op == nil || op.Result != nil {
		return
	}
	result := &control.StorageReport{ID: op.ID}
	switch {
	case op.Session != session:
		result.Error = "remote node restarted, previous storage result unknown"
	case r == nil || r.ID != op.ID:
		return
	case r.Error != "":
		result.Error = safeStorageText(r.Error)
		if op.Kind == "import" && r.ErrorCode == limitExceeded {
			result.ErrorCode = limitExceeded
		}
	case op.Kind == "scan" || op.Kind == "link" || op.Kind == "import":
		if !packages.DigestOK(r.Digest) || r.Size < 0 || op.Digest != "" && r.Digest != op.Digest {
			result.Error = "unexpected package digest or size"
		} else {
			result.Digest, result.Size = r.Digest, r.Size
		}
	case op.Kind == "verify":
		result.Invalid = safeStorageText(r.Invalid)
		switch {
		case r.Integrity == packages.Healthy && r.Invalid == "" || r.Integrity.Broken() && r.Invalid != "":
			result.Integrity = r.Integrity
		case r.Integrity == "" && r.Invalid == "": // Prior workers reported only success or an error.
			result.Integrity = packages.Healthy
		default:
			result.Integrity = packages.Unknown
			if result.Invalid == "" {
				result.Invalid = "invalid verification report"
			}
		}
	case isInstanceAction(op.Kind):
		if r.Next != "" && (op.Kind != "gc" || !identity.ValidName(r.Next) || r.Next <= op.After || len(r.Rows) != gcPage || r.Rows[len(r.Rows)-1].Ref != r.Next) {
			result.Error = "invalid cleanup cursor"
		} else if data, _ := json.Marshal(r.Rows); len(data) > maxStorageRowsBytes {
			result.Error = "remote node cleanup report too large"
		} else {
			result.Next = r.Next
			result.Rows = []control.Cleanup{}
			for _, row := range r.Rows {
				result.Rows = append(result.Rows, control.Cleanup{Ref: safeStorageText(row.Ref), Reason: safeStorageText(row.Reason)})
			}
		}
	case op.Kind != "delete":
		result.Error = "unknown storage operation"
	}
	if op.Kind == "delete" && ownsCleanup(st, node, op) {
		v := st.Catalog.Versions[op.Ref]
		if v != nil && v.Digest == op.Digest {
			if result.Error == "" {
				delete(v.Replicas, node)
			} else if rep, ok := v.Replicas[node]; ok {
				rep.RecordCheck(packages.Unknown, "interrupted cleanup, run gdac package verify")
				v.Replicas[node] = rep
			}
		}
		delete(st.Catalog.Pruning, op.Digest)
	}
	op.Result = result
	op.CompletedAt = time.Now().Unix()
	// The voter must still be able to fence a completed but uncommitted
	// link or verify receipt when the host withdraws a root.
	if op.Kind != "link" && op.Kind != "verify" {
		op.Path = ""
	}
}

const maxStorageRowsBytes = 64 << 10

// Only the polling loop touches the slot. Filesystem operations run off the
// heartbeat path, including directory scans and calls back to the gateway.
func (s *server) storageTick(ctx context.Context, op *control.StorageOperation) {
	if op == nil || op.Session != s.facts.Session {
		s.storageDone = nil
		return
	}
	if op.ID != s.storageID {
		done := make(chan control.StorageReport, 1)
		s.storageID, s.storageDone = op.ID, done
		go func() { done <- s.runStorage(ctx, *op) }()
	}
	select {
	case r := <-s.storageDone:
		s.storageDone = nil
		s.pending.Storage = &r
	default:
	}
}

func (s *server) runStorage(ctx context.Context, op control.StorageOperation) control.StorageReport {
	r := control.StorageReport{ID: op.ID}
	var err error
	switch op.Kind {
	case "scan", "link", "import":
		r.Digest, r.Size, err = s.stagePackage(ctx, op.Kind, op.Path, op.Digest)
	case "verify":
		path := s.storage.Path(op.Digest)
		if op.OutputJob != "" {
			path, err = s.outputPath(op.OutputJob, op.Path)
			if err != nil {
				return control.StorageReport{ID: op.ID, Error: err.Error()}
			}
		} else if op.Path != "" {
			if !s.permitted(op.Path) {
				return control.StorageReport{ID: op.ID, Error: "link outside approved roots"}
			}
			path = op.Path
		}
		var e error
		r.Integrity, e = packages.Check(path, op.Digest)
		if e != nil {
			r.Invalid = safeStorageText(e.Error())
		}
	case "delete":
		err = s.storage.DeleteManaged(op.Digest)
	case "gc", "instance-pin", "instance-unpin":
		if op.Kind == "gc" {
			s.gcMu.Lock()
			r.Rows, r.Next, err = s.collectPage(ctx, op.Apply, false, time.Now, op.After, true, s.gcEvidence)
			s.gcMu.Unlock()
		} else {
			r.Rows, err = s.instanceAction(ctx, op.Kind, op.Path, op.Apply)
		}
		if data, _ := json.Marshal(r.Rows); len(data) > maxStorageRowsBytes {
			r.Rows = nil
			err = errors.New("cleanup report too large, inspect the node before retrying")
		}
	default:
		err = errors.New("unknown storage operation")
	}
	if err != nil {
		r.Error = safeStorageText(err.Error())
		r.ErrorCode = diagnostic.Code(err, "")
	}
	return r
}

func (s *server) stagePackage(ctx context.Context, kind, path, expected string) (string, int64, error) {
	if !s.permitted(path) {
		return "", 0, errors.New("expected an absolute path under the node inbox or an approved link root")
	}
	m, err := packages.Scan(path)
	if err != nil {
		return "", 0, err
	}
	digest, size, err := m.IdentifyForRegistration()
	if err != nil {
		return "", 0, err
	}
	if expected != "" && digest != expected {
		return "", 0, diagnostic.Errorf("digest_mismatch", "manifest does not match expected digest")
	}
	if kind == "scan" {
		return digest, size, nil
	}
	if kind == "import" {
		if err := s.storage.ImportContext(ctx, path, m, digest); err != nil {
			return "", 0, err
		}
	}
	return digest, size, s.saveManifest(m, digest)
}
