package daemon

import (
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strconv"

	"gdac/internal/identity"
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
	if j.Result == "" || !j.Latest().Released {
		http.Error(w, "wait for closure and resource release", 409)
		return
	}
	dir := filepath.Join(s.executor.Backend.Root, "outputs", id)
	q := r.URL.Query()
	if !q.Has("file") {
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
	f, err := packages.OpenFile(dir, packages.Entry{Path: q.Get("file"), Size: size})
	if err != nil {
		http.Error(w, "output unavailable or changed", 409)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.CopyN(w, f, size)
}
