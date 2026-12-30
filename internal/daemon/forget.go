package daemon

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/packages"
)

// A fresh check is required even for records previously marked invalid.
// Only the owning node inspects its filesystem. The voter chooses the exact
// path / digest and binds the response to this remote session.
func (s *server) checkReplica(ctx context.Context, remote, session string, v *control.Version) (control.Replica, *control.StorageOperation, error) {
	var empty control.Replica
	if remote == "" {
		path, err := s.replicaPath(v)
		if err != nil {
			return empty, nil, err
		}
		r := v.Replicas[s.cfg.ID]
		integrity, err := packages.Check(path, v.Digest)
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		r.RecordCheck(integrity, detail)
		return r, nil, nil
	}
	r, ok := v.Replicas[remote]
	if !ok {
		return empty, nil, errors.New("missing replica")
	}
	op := &control.StorageOperation{Kind: "verify", Session: session, Ref: v.Ref(), Digest: v.Digest}
	if r.Origin == "publish" {
		op.OutputJob = r.Job
		op.Path = r.Path
	}
	if r.Origin == "link" {
		op.Path = r.Path
	}
	report, err := s.remoteOperation(ctx, remote, op)
	if err != nil {
		return empty, nil, err
	}
	r.RecordCheck(report.Integrity, report.Invalid)
	return r, op, nil
}

func checkReceipt(st *control.State, f control.Fleet, remote string, op *control.StorageOperation) error {
	if op == nil {
		return nil
	}
	slot := st.Storage[remote]
	if f[remote].Session != op.Session || slot == nil || slot.ID != op.ID || slot.Result == nil || slot.Result.Error != "" {
		return errors.New("remote operation superseded, retry")
	}
	delete(st.Storage, remote)
	return nil
}

// Forget never unlinks an object. Keep each decision close to its scan and
// recheck the protections in the same transaction as the catalog update.
func (s *server) forgetReplicas(ctx context.Context, a api.StorageAction, remote string) ([]api.Cleanup, error) {
	if a.Target == "" || a.Broken == (a.Ref != "") || a.Auto || a.UnusedSeconds != 0 {
		return nil, diagnostic.Errorf("invalid_argument", "select a node and either one package or --broken")
	}
	if !a.Broken {
		if _, _, err := packages.ParseRef(a.Ref); err != nil {
			return nil, err
		}
	}
	st, view, err := s.state(ctx)
	if err != nil {
		return nil, err
	}
	f, err := fleet(view, st)
	if err != nil {
		return nil, err
	}
	node := a.Target
	session := f[node].Session
	if session == "" || !view.Confirmed(node, time.Now().UnixMilli()) {
		return nil, errors.New("cannot verify replicas on an offline or unconfirmed node")
	}
	rows := []api.Cleanup{}
	for _, ref := range slices.Sorted(maps.Keys(st.Catalog.Versions)) {
		v := st.Catalog.Versions[ref]
		original, ok := v.Replicas[node]
		if !ok || !a.Broken && ref != a.Ref {
			continue
		}
		row := api.Cleanup{Ref: ref}
		if why := st.ReplicaProtection(ref, node, false, time.Now()); why != "" {
			row.Reason = why
			rows = append(rows, row)
			continue
		}
		checked, op, err := s.checkReplica(ctx, remote, session, v)
		if err != nil {
			return nil, err
		}
		switch {
		case checked.Availability != "available":
			row.Integrity = packages.Unknown
			row.Reason = "unavailable, could not verify"
		case !checked.Integrity.Broken():
			row.Integrity = checked.Integrity
			row.Reason = "healthy"
		default:
			row.Integrity = checked.Integrity
			row.Reason = "would forget registration, files untouched"
			if a.Apply {
				err = s.recordFor(ctx, remote, func(current *control.State, f control.Fleet) error {
					if f[node].Session != session {
						return errors.New("node session changed, verify again")
					}
					if err := checkReceipt(current, f, remote, op); err != nil {
						return err
					}
					now := current.Catalog.Versions[ref]
					if now == nil || now.Input != v.Input || now.Replicas[node] != original {
						return errors.New("replica changed, verify again")
					}
					if why := current.ReplicaProtection(ref, node, false, time.Now()); why != "" {
						return errors.New(why)
					}
					delete(now.Replicas, node)
					return nil
				})
				if err != nil {
					return nil, err
				}
				row.Forgotten = true
				row.Reason = "forgot registration, files untouched"
			}
		}
		rows = append(rows, row)
	}
	if !a.Broken {
		if len(rows) == 0 {
			return nil, diagnostic.Errorf("not_found", "no replica of %s on %s", a.Ref, node)
		}
		if a.Apply && !rows[0].Forgotten {
			return nil, diagnostic.Errorf("replica_protected", "cannot forget %s on %s: %s", a.Ref, node, rows[0].Reason)
		}
	}
	return rows, nil
}
