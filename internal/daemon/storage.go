package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/local"
	"gdac/internal/packages"
)

func (s *server) state(ctx context.Context) (*control.State, cluster.View, error) {
	if s.worker != nil || s.entry != nil {
		var reply remoteView
		var err error
		if s.entry != nil {
			err = s.entry.Call(ctx, "", "/v1/entry/view", s.facts.Session, &reply)
		} else {
			err = s.worker.Call(ctx, "", "/v1/worker/view", struct{}{}, &reply)
		}
		if err != nil {
			return nil, cluster.View{}, err
		}
		v := cluster.View{Network: cluster.Network{Nodes: reply.Peers}, Active: map[string]cluster.Presence{}}
		for id := range reply.Peers {
			v.Active[id] = cluster.Presence{}
		}
		return &reply.State, v, nil
	}
	v, err := s.read(ctx)
	if err != nil {
		return nil, v, err
	}
	st, err := control.Decode(v.State)
	return st, v, err
}

func (s *server) record(ctx context.Context, update func(*control.State, control.Fleet) error) error {
	return s.recordFor(ctx, "", update)
}

func (s *server) recordFor(ctx context.Context, remote string, update func(*control.State, control.Fleet) error) error {
	for {
		st, v, err := s.state(ctx)
		if err != nil {
			return err
		}
		f, err := fleet(v, st)
		if err != nil {
			return err
		}
		if remote != "" {
			member := v.Network.Nodes[remote]
			if member.Phase != cluster.Active || member.Kind().Votes() || f[remote].Session == "" {
				return errors.New("storage node offline or inactive")
			}
		}
		if err := update(st, f); err != nil {
			return err
		}
		data, err := json.Marshal(st)
		if err != nil {
			return err
		}
		if remote != "" {
			err = s.session.RecordNodeEdit(ctx, v, data, remote)
		} else {
			err = s.session.Record(ctx, v, data)
		}
		if !errors.Is(err, cluster.ErrConflict) {
			return err
		}
	}
}

func (s *server) manifestPath(digest string) string {
	return filepath.Join(s.storage.Root, "manifests", digest)
}
func (s *server) saveManifest(m packages.Manifest, digest string) error {
	if !packages.DigestOK(digest) {
		return errors.New("invalid digest")
	}
	path := s.manifestPath(digest)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return local.Write(path, m)
}

func (s *server) replicaPath(v *control.Version) (string, error) {
	r, ok := v.Replicas[s.cfg.ID]
	if !ok || !packages.DigestOK(v.Digest) {
		return "", errors.New("missing local replica")
	}
	if r.Origin == "publish" {
		return s.outputPath(r.Job, r.Path)
	}
	if r.Origin == "link" {
		roots, err := config.ReadRoots(s.dir, s.cfg.LinkRoots)
		if err != nil || !roots.Allows(r.Path) {
			return "", errors.New("link outside approved roots")
		}
		return r.Path, nil
	}
	return s.storage.Path(v.Digest), nil
}

func (s *server) storageAction(w http.ResponseWriter, r *http.Request) {
	var a api.StorageAction
	if !readJSON(w, r, &a) {
		return
	}
	node := s.cfg.ID
	remote := ""
	if a.Broken && a.Kind != "forget" {
		http.Error(w, "--broken requires package forget", 400)
		return
	}
	if a.ExpectedDigest != "" && ((a.Kind != "link" && a.Kind != "import") || !packages.DigestOK(a.ExpectedDigest)) {
		http.Error(w, "invalid expected digest", 400)
		return
	}
	ctx := r.Context()
	if a.Kind != "storage" {
		g, _ := ctx.Value(grantKey{}).(clientGrant)
		g.level = cluster.Operator
		ctx = context.WithValue(ctx, grantKey{}, g)
		v, err := s.read(ctx)
		if err != nil {
			readError(w, err)
			return
		}
		if a.Kind != "transfer" && a.Target != "" && a.Target != node {
			member := v.Network.Nodes[a.Target]
			if member.Phase != cluster.Active || member.Kind().Votes() || a.Kind == "allow-auto" {
				http.Error(w, "storage target must match the serving node or an active worker or entry", 400)
				return
			}
			if isInstanceAction(a.Kind) && member.Kind() == cluster.Entry {
				http.Error(w, "entry nodes have no job environments to collect", 400)
				return
			}
			node, remote = a.Target, a.Target
		}
		if a.Kind == "usage" {
			if !v.Confirmed(node, time.Now().UnixMilli()) {
				writeAPIError(w, diagnostic.Errorf("storage_unavailable", "cannot confirm storage on an offline or unconfirmed node"), 409)
				return
			}
			if remote != "" {
				respond(w, api.StorageUsage{Node: node, Endpoint: v.Network.Nodes[node].API})
				return
			}
			s.showUsage(w, r.WithContext(ctx))
			return
		}
		if a.Kind == "roots" {
			if !v.Confirmed(node, time.Now().UnixMilli()) {
				http.Error(w, "cannot confirm package roots on an offline or unconfirmed node", 409)
				return
			}
			if remote != "" {
				respond(w, api.Roots{Node: node, Endpoint: v.Network.Nodes[node].API})
				return
			}
			s.showRoots(w, r)
			return
		}
	}
	if isInstanceAction(a.Kind) {
		var rows []api.Cleanup
		var err error
		if remote != "" {
			rows = []api.Cleanup{}
			var after, session string
			for {
				op := &control.StorageOperation{Kind: a.Kind, Apply: a.Apply, Path: a.Path, After: after, Session: session}
				var report *control.StorageReport
				report, err = s.remoteOperation(ctx, remote, op)
				if err != nil {
					break
				}
				rows = append(rows, report.Rows...)
				if report.Next == "" {
					break
				}
				after, session = report.Next, op.Session
			}
		} else {
			rows, err = s.instanceAction(ctx, a.Kind, a.Path, a.Apply)
		}
		if err != nil {
			writeAPIError(w, err, 409)
			return
		}
		respond(w, rows)
		return
	}
	if a.Kind == "forget" {
		rows, err := s.forgetReplicas(ctx, a, remote)
		if err != nil {
			writeAPIError(w, err, 409)
			return
		}
		respond(w, rows)
		return
	}
	if a.Kind == "prune" {
		if a.Apply && !a.Auto && a.Ref == "" {
			http.Error(w, "explicit cleanup selection required", 400)
			return
		}
		plan, err := s.prune(ctx, a)
		if err != nil {
			writeAPIError(w, err, 409)
			return
		}
		respond(w, plan)
		return
	}
	var reply any
	var digest string
	var size int64
	var reg control.Replica
	var checked *control.Version
	var verified control.Replica
	var op *control.StorageOperation
	switch a.Kind {
	case "link", "import":
		if _, _, err := packages.ParseRef(a.Ref); err != nil || !filepath.IsAbs(a.Path) || filepath.Clean(a.Path) != a.Path || len(a.Path) > 4096 {
			http.Error(w, "expected name@version and an absolute path under the node inbox or an approved link root", 400)
			return
		}
		// Avoid copying a large tree when the name is already taken.
		// Check again inside the catalog transaction after staging.
		st, _, err := s.state(ctx)
		if err != nil {
			readError(w, err)
			return
		}
		if err := st.CheckReservation(a.Ref); err != nil {
			writeAPIError(w, err, 409)
			return
		}
		if remote != "" {
			op = &control.StorageOperation{Kind: a.Kind, Path: a.Path, Ref: a.Ref, Digest: a.ExpectedDigest}
			if known := st.Catalog.Versions[a.Ref]; known != nil {
				if op.Digest != "" && op.Digest != known.Digest {
					http.Error(w, "expected digest conflicts with published version", 409)
					return
				}
				op.Digest = known.Digest
			}
			if op.Digest == "" {
				op.Kind = "scan"
			}
			report, err := s.remoteOperation(ctx, remote, op)
			if err != nil {
				writeAPIError(w, err, 409)
				return
			}
			digest, size = report.Digest, report.Size
			if op.Kind == "scan" {
				w.Header().Set(api.ErrorCodeHeader, api.ConfirmationRequired)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				respond(w, api.Publication{Node: remote, Ref: a.Ref, Size: size, Digest: digest})
				return
			}
		} else {
			var err error
			digest, size, err = s.stagePackage(ctx, a.Kind, a.Path, a.ExpectedDigest)
			if err != nil {
				writeAPIError(w, err, 409)
				return
			}
		}
		reg = control.Replica{Origin: a.Kind, LastUsed: time.Now().Unix()}
		if a.Kind == "link" {
			reg.Path = a.Path
		}
	case "verify":
		st, _, err := s.state(ctx)
		if err != nil {
			writeAPIError(w, err, 503)
			return
		}
		checked = st.Catalog.Versions[a.Ref]
		if checked == nil {
			http.Error(w, "unknown version", 404)
			return
		}
		if st.Catalog.Pruning[checked.Digest].ID != "" {
			http.Error(w, "cleanup pending", 409)
			return
		}
		verified, op, err = s.checkReplica(ctx, remote, "", checked)
		if err != nil {
			writeAPIError(w, err, 409)
			return
		}
	case "storage":
		st, view, err := s.state(ctx)
		if err != nil {
			writeAPIError(w, err, 503)
			return
		}
		if a.Target != "" || a.Ref != "" || a.Auto || a.UnusedSeconds != 0 {
			cutoff := time.Now().Unix() - a.UnusedSeconds
			for ref, v := range st.Catalog.Versions {
				for id, r := range v.Replicas {
					if a.Target != "" && id != a.Target || a.Auto && r.Origin != "auto" || r.LastUsed > cutoff {
						delete(v.Replicas, id)
					}
				}
				filtered := a.Target != "" || a.Auto || a.UnusedSeconds != 0
				if filtered && len(v.Replicas) == 0 || a.Ref != "" && a.Ref != ref {
					delete(st.Catalog.Versions, ref)
				}
			}
			for id, t := range st.Catalog.Transfers {
				if a.Ref != "" && t.Ref != a.Ref || a.Target != "" && a.Target != t.Target && a.Target != t.Source || a.Auto && t.Job == "" {
					delete(st.Catalog.Transfers, id)
				}
			}
		}
		viewer := view.Network.Nodes[caller(ctx)].Access == cluster.Viewer
		now := time.Now().UnixMilli()
		for _, v := range st.Catalog.Versions {
			for id, r := range v.Replicas {
				if viewer {
					r.Path = ""
				}
				if r.Integrity == "" {
					r.Integrity = packages.Unknown
				}
				if !view.Confirmed(id, now) {
					r.Availability = "unavailable"
				} else if r.Availability == "" {
					r.Availability = "unknown"
				}
				v.Replicas[id] = r
			}
		}
		respond(w, st.Catalog)
		return
	}
	err := s.recordFor(ctx, remote, func(st *control.State, f control.Fleet) error {
		c := &st.Catalog
		// Recheck on each snapshot. Root withdrawal also advances the state
		// revision, so a scan started before withdrawal cannot commit late.
		if remote == "" && (a.Kind == "link" || a.Kind == "verify" && checked.Replicas[node].Origin == "link") {
			path := a.Path
			if a.Kind == "verify" {
				path = checked.Replicas[node].Path
			}
			roots, err := s.readRoots()
			if err != nil || !roots.Allows(path) {
				return errors.New("package root changed, recheck local access")
			}
		}
		if err := checkReceipt(st, f, remote, op); err != nil {
			return err
		}
		switch a.Kind {
		case "link", "import":
			if err := st.CheckReservation(a.Ref); err != nil {
				return err
			}
			if err := c.Register(node, a.Ref, digest, size, reg); err != nil {
				return err
			}
			reply = c.Versions[a.Ref]
		case "transfer":
			t, err := c.Request(a.Ref, a.Target, "", f)
			if err != nil {
				return err
			}
			reply = t
		case "pin", "verify", "unlink", "allow-auto":
			v := c.Versions[a.Ref]
			if v == nil {
				return errors.New("unknown package version")
			}
			if c.Pruning[v.Digest].ID != "" {
				return errors.New("cleanup already pending")
			}
			if a.Kind == "allow-auto" {
				if c.NoAuto == nil {
					c.NoAuto = map[string]bool{}
				}
				c.NoAuto[v.Name] = !a.Enabled
				reply = a.Enabled
				return nil
			}
			rep, ok := v.Replicas[node]
			if !ok {
				return errors.New("not present on this node")
			}
			switch a.Kind {
			case "pin":
				rep.Pinned = a.Enabled
			case "verify":
				if checked.Replicas[node] != rep {
					return errors.New("replica changed, verify again")
				}
				rep = verified
			case "unlink":
				if !rep.Reference() {
					return errors.New("unlink only applies to external directories or job outputs")
				}
				if rep.Pinned && rep.Origin == "publish" {
					return errors.New("unpin this output first")
				}
				if inUse(st, v, node) {
					return errors.New("replica in use")
				}
				delete(v.Replicas, node)
				reply = v
				return nil
			}
			v.Replicas[node] = rep
			reply = rep
		default:
			return errors.New("unknown storage operation")
		}
		return nil
	})
	if err != nil {
		writeAPIError(w, err, 409)
		return
	}
	respond(w, reply)
}

func inUse(st *control.State, v *control.Version, node string) bool {
	for _, j := range st.Jobs {
		if j.Result != "" && (j.Latest() == nil || j.Latest().Settled()) {
			continue
		}
		for _, r := range j.Requirements() {
			if r.Name == v.Name && r.Matches(v.Version) {
				return true
			}
		}
	}
	for _, t := range st.Catalog.Transfers {
		if !t.Done && t.Digest == v.Digest && (t.Source == node || t.Target == node) {
			return true
		}
	}
	return false
}

func (s *server) prune(ctx context.Context, a api.StorageAction) ([]api.Cleanup, error) {
	if a.UnusedSeconds < 0 || a.UnusedSeconds > 100*365*86400 {
		return nil, errors.New("invalid unused duration")
	}
	st, v, err := s.state(ctx)
	if err != nil {
		return nil, err
	}
	f, err := fleet(v, st)
	if err != nil {
		return nil, err
	}
	before := time.Now().Add(-time.Duration(a.UnusedSeconds) * time.Second)
	node := s.cfg.ID
	if a.Target != "" {
		node = a.Target
	}
	var plan []api.Cleanup
	for _, ref := range slices.Sorted(maps.Keys(st.Catalog.Versions)) {
		ver := st.Catalog.Versions[ref]
		if a.Ref != "" && ref != a.Ref {
			continue
		}
		if _, ok := ver.Replicas[node]; !ok {
			continue
		}
		row := api.Cleanup{Ref: ref}
		keeper, why := st.PruneCandidate(ref, node, f, a.Auto, before)
		if why != "" {
			row.Reason = why
			plan = append(plan, row)
			continue
		}
		row.Reason = fmt.Sprintf("eligible if %s confirms protected copy", keeper)
		row.Bytes = ver.Size
		for alt, other := range st.Catalog.Versions {
			if alt != ref && other.Digest == ver.Digest && other.Replicas[node].Origin != "" && !other.Replicas[node].Reference() {
				row.Bytes = 0
			}
		}
		if a.Apply {
			row.Reason, err = s.removeReplica(ctx, node, ref, before, a.Auto)
			if err != nil {
				return plan, err
			}
			if row.Reason != api.RemovedReplica {
				row.Bytes = 0
			}
		}
		plan = append(plan, row)
	}
	return plan, nil
}
