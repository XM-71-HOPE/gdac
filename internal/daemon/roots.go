package daemon

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/identity"
	"gdac/internal/packages"
)

func (s *server) readRoots() (config.PackageRoots, error) {
	lock, err := config.LockRoots(s.dir, false)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	return config.ReadRoots(s.dir, s.cfg.LinkRoots)
}
func (s *server) permitted(dir string) bool {
	roots, err := s.readRoots()
	return err == nil && roots.Allows(dir)
}

func (s *server) showRoots(w http.ResponseWriter, r *http.Request) {
	roots, err := s.readRoots()
	if err != nil {
		writeAPIError(w, err, 409)
		return
	}
	respond(w, api.Roots{Node: s.cfg.ID, Roots: roots})
}

func rootImpact(st *control.State, req api.WithdrawRoot) api.RootImpact {
	affected := []string{}
	lost := func(path string) bool { return config.Within(req.Path, path) && !req.Remaining.Allows(path) }
	for ref, v := range st.Catalog.Versions {
		r := v.Replicas[req.Node]
		if r.Origin == "link" && lost(r.Path) {
			affected = append(affected, ref)
		}
	}
	slices.Sort(affected)
	out := api.RootImpact{Affected: affected}
	if !req.Force && len(affected) > 0 {
		return out
	}
	// A previously issued scan or verification must never install a stale
	// successful result after the registration fence. No managed files change.
	if op := st.Storage[req.Node]; op != nil && (op.Kind == "link" || op.Kind == "verify" && op.OutputJob == "") && op.Path != "" && lost(op.Path) {
		delete(st.Storage, req.Node)
	}
	for _, ref := range affected {
		v := st.Catalog.Versions[ref]
		r := v.Replicas[req.Node]
		r.RecordCheck(packages.Unknown, "package root removed; restore access and run gdac package verify")
		v.Replicas[req.Node] = r
	}
	out.Applied = true
	return out
}

func (s *server) withdrawRoot(w http.ResponseWriter, r *http.Request) {
	var req api.WithdrawRoot
	if !readJSON(w, r, &req) {
		return
	}
	id, ok := strings.CutPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "node-")
	if !ok || !identity.ValidName(id) || id != req.Node || !config.RootPath(req.Path) {
		http.Error(w, "own node certificate and absolute root required", 403)
		return
	}
	for _, root := range req.Remaining {
		if !config.RootPath(root.Path) {
			http.Error(w, "invalid remaining root", 400)
			return
		}
	}
	ctx := r.Context()
	for {
		st, v, err := s.state(ctx)
		if err != nil {
			readError(w, err)
			return
		}
		if v.Network.Nodes[id].Phase != cluster.Active || !v.Confirmed(id, time.Now().UnixMilli()) {
			http.Error(w, "cannot confirm impact on an offline node", 409)
			return
		}
		result := rootImpact(st, req)
		if result.Applied {
			data, err := json.Marshal(st)
			if err == nil {
				err = s.session.RecordNodeEdit(ctx, v, data, id)
			}
			if errors.Is(err, cluster.ErrConflict) {
				continue
			}
			if err != nil {
				writeAPIError(w, err, 503)
				return
			}
		}
		respond(w, result)
		return
	}
}
