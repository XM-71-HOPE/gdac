package daemon

import (
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
)

func (s *server) outputs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, _, err := s.state(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	j := st.Jobs[id]
	if !identity.ValidName(id) || j == nil || j.Latest() == nil || j.Latest().Node != s.cfg.ID || !j.Started {
		http.Error(w, "no output on this node", 404)
		return
	}
	if j.Result == "" || !j.Latest().Released || j.Allocation != nil || j.Latest().Uncertain != "" {
		http.Error(w, "wait for closure and resource release", 409)
		return
	}
	dir := filepath.Join(s.executor.Backend.Root, "outputs", id)
	if r.Pattern == "GET /v1/outputs/{id}/subtree" {
		dir, err = s.outputPath(id, r.URL.Query().Get("path"))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	serveTree(w, r, dir, nil)
}

type exportRequest struct{ Client, Ref, Digest string }

func exportReplica(st *control.State, v cluster.View, node string, req exportRequest) *control.Version {
	if !v.Network.Allows(req.Client, cluster.Operator) {
		return nil
	}
	version := st.Catalog.Versions[req.Ref]
	if version == nil || version.Digest != req.Digest {
		return nil
	}
	rep, ok := version.Replicas[node]
	if !ok || rep.Invalid != "" {
		return nil
	}
	copy := *version
	copy.Replicas = map[string]control.Replica{node: rep}
	return &copy
}

// Reauthorize the client and the exact replica on every request. A detached
// node receives only its own replica, never a caller-selected filesystem path.
func (s *server) exportPackage(w http.ResponseWriter, r *http.Request) {
	client, ok := strings.CutPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "cli-")
	req := exportRequest{client, r.URL.Query().Get("ref"), r.PathValue("digest")}
	if !ok || !identity.ValidName(client) || !packages.DigestOK(req.Digest) {
		http.Error(w, "invalid package request", 403)
		return
	}
	remote := s.worker
	if remote == nil {
		remote = s.entry
	}
	var version *control.Version
	if remote != nil {
		if err := remote.Call(r.Context(), "", "/v1/worker/export", req, &version); err != nil {
			http.Error(w, "cannot confirm replica access", 503)
			return
		}
	} else {
		st, v, err := s.state(r.Context())
		if err != nil {
			readError(w, err)
			return
		}
		version = exportReplica(st, v, s.cfg.ID, req)
	}
	if version == nil {
		http.Error(w, "operator access and an available replica required", 403)
		return
	}
	dir, err := s.replicaPath(version)
	if err != nil {
		http.Error(w, "invalid replica path", 409)
		return
	}
	var m packages.Manifest
	if err := local.Read(s.manifestPath(req.Digest), &m); err != nil {
		http.Error(w, "manifest unavailable", 409)
		return
	}
	if digest, _, err := m.Identify(); err != nil || digest != req.Digest {
		http.Error(w, "manifest mismatch", 409)
		return
	}
	serveTree(w, r, dir, &m)
}

func serveTree(w http.ResponseWriter, r *http.Request, dir string, manifest *packages.Manifest) {
	q := r.URL.Query()
	if !q.Has("file") {
		if manifest != nil {
			respond(w, *manifest)
			return
		}
		m, err := packages.Scan(dir)
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		respond(w, m)
		return
	}
	size, err := strconv.ParseInt(q.Get("size"), 10, 64)
	if err != nil || size < 0 || !fs.ValidPath(q.Get("file")) {
		http.Error(w, "invalid file request", 400)
		return
	}
	if manifest != nil {
		i, ok := slices.BinarySearchFunc(*manifest, q.Get("file"), func(e packages.Entry, path string) int { return strings.Compare(e.Path, path) })
		if !ok || (*manifest)[i].Dir || (*manifest)[i].Size != size {
			http.Error(w, "file not in package manifest", 404)
			return
		}
	}
	f, err := packages.OpenFile(dir, packages.Entry{Path: q.Get("file"), Size: size})
	if err != nil {
		http.Error(w, "output unavailable or changed", 409)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.CopyN(w, f, size)
}
