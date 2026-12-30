package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/identity"
)

// Preserve plain HTTP errors for existing clients. New clients can use the
// code without parsing text (which may include user-supplied values).
func writeAPIError(w http.ResponseWriter, err error, status int) {
	if code := diagnostic.Code(err, ""); code != "" {
		w.Header().Set(api.ErrorCodeHeader, code)
	}
	http.Error(w, err.Error(), status)
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("API response failed: %s", err)
	}
}
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readLimitedJSON(w, r, v, 256<<10)
}

func readLimitedJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	// encoding/json replaces invalid bytes with U+FFFD. Reject them before
	// decoding so different descriptions cannot collapse to the same receipt.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeAPIError(w, err, http.StatusBadRequest)
		return false
	}
	if !utf8.Valid(body) {
		http.Error(w, "JSON request must be valid UTF-8", http.StatusBadRequest)
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		writeAPIError(w, err, 400)
		return false
	}
	if d.Decode(new(any)) != io.EOF {
		http.Error(w, "unexpected trailing data", 400)
		return false
	}
	return true
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/network", s.require(cluster.Viewer, s.network))
	mux.HandleFunc("POST /v1/invite", s.require(cluster.Admin, s.network))
	mux.HandleFunc("POST /v1/forget", s.require(cluster.Admin, s.network))
	mux.HandleFunc("POST /v1/remove", s.require(cluster.Admin, s.network))
	mux.HandleFunc("POST /v1/access", s.require(cluster.Admin, s.network))
	mux.HandleFunc("POST /v1/recover", s.require(cluster.None, s.network))
	mux.HandleFunc("GET /v1/status", s.require(cluster.Viewer, s.status))
	mux.HandleFunc("GET /v1/snapshot", s.require(cluster.Viewer, s.status))
	mux.HandleFunc("GET /v1/exports/{digest}", s.exportPackage)
	mux.HandleFunc("GET /v1/storage-usage", s.require(cluster.Operator, s.showUsage))
	mux.HandleFunc("GET /v1/package-roots", s.require(cluster.Operator, s.showRoots))
	mux.HandleFunc("GET /v1/outputs/{id}", s.require(cluster.Operator, s.outputs))
	mux.HandleFunc("GET /v1/outputs/{id}/subtree", s.require(cluster.Operator, s.outputs))
	mux.HandleFunc("POST /v1/storage", s.require(cluster.Viewer, s.storageAction))

	mux.HandleFunc("GET /v1/logs/{id}", s.require(cluster.Operator, s.logs))
	mux.HandleFunc("POST /v1/actions", s.require(cluster.Operator, s.action))
	mux.HandleFunc("POST /v1/check", s.require(cluster.Viewer, s.action))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", 403)
			return
		}
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/peer/") {
			s.peer(w, r)
			return
		}
		exporting := r.Method == "GET" && (strings.HasPrefix(r.URL.Path, "/v1/exports/") || r.URL.Path == "/v1/package-roots" || r.URL.Path == "/v1/storage-usage")
		if s.cfg.Kind() == cluster.Entry && !exporting {
			s.relay(w, r)
			return
		}
		if s.worker != nil {
			if r.Method != "GET" || !(exporting || strings.HasPrefix(r.URL.Path, "/v1/logs/") || strings.HasPrefix(r.URL.Path, "/v1/outputs/")) {
				http.Error(w, "worker does not serve the control API", 403)
				return
			}
		} else if r.Method == "POST" && (strings.HasPrefix(r.URL.Path, "/v1/worker/") || strings.HasPrefix(r.URL.Path, "/v1/entry/")) {
			timeout := 8 * time.Second
			if r.URL.Path == "/v1/worker/publication" {
				timeout = 2 * time.Minute
			}
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			if r.URL.Path == "/v1/worker/withdraw-root" {
				s.withdrawRoot(w, r.WithContext(ctx))
			} else if strings.HasPrefix(r.URL.Path, "/v1/entry/") {
				s.entryRequest(w, r.WithContext(ctx))
			} else {
				s.workerRequest(w, r.WithContext(ctx))
			}
			return
		}
		if r.Method == "POST" &&
			((r.URL.Path == "/v1/join" && strings.HasPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "join-")) ||
				(r.URL.Path == "/v1/leave" && r.TLS.PeerCertificates[0].Subject.CommonName == "node-"+s.cfg.ID)) {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			s.network(w, r.WithContext(ctx))
			return
		}
		timeout := 8 * time.Second
		if exporting || r.URL.Path == "/v1/storage" || strings.HasPrefix(r.URL.Path, "/v1/outputs/") {
			timeout = 24 * time.Hour
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	v, err := s.read(r.Context())
	if err != nil {
		readError(w, err)
		return
	}
	st, err := control.Decode(v.State)
	if err != nil {
		writeAPIError(w, err, 500)
		return
	}
	f, err := fleet(v, st)
	if err != nil {
		writeAPIError(w, err, 500)
		return
	}
	if r.URL.Path == "/v1/snapshot" {
		respond(w, st.Snapshot(f))
		return
	}
	p, err := st.Preview(f)
	if err != nil {
		writeAPIError(w, err, 500)
		return
	}
	access := v.Network.Nodes[caller(r.Context())].Access
	if access == cluster.Viewer {
		// Keep hook presence for the inspector, never send shell text.
		for _, j := range st.Jobs {
			c := &j.Spec.Commands
			for _, script := range []*string{&c.Start, &c.Interrupt, &c.Resume, &c.Finalize, &c.OnFailure} {
				if *script != "" {
					*script = "[redacted]"
				}
			}
		}
	}
	respond(w, api.Status{Members: v.Network.Nodes, Health: nodeHealth(v, f, time.Now().UnixMilli()), Access: access, Gateways: v.Network.Gateways(), Endpoints: v.Network.Endpoints(), Leader: v.Leader, Term: v.Term, Jobs: st.Jobs, Fleet: f, Plan: p})
}

// Keep presence out of the scheduler. Registration, resource checks and
// execution evidence retain their existing meanings even during an election.
func nodeHealth(v cluster.View, fleet control.Fleet, now int64) map[string]api.NodeHealth {
	out := make(map[string]api.NodeHealth, len(v.Network.Nodes))
	for id, member := range v.Network.Nodes {
		if member.Phase != cluster.Active {
			continue
		}
		h := api.NodeHealth{Presence: "offline"}
		if _, ok := fleet[id]; ok {
			h.Presence = "unconfirmed"
			h.LastSeenAt = v.LastSeen(id)
			if v.Confirmed(id, now) {
				h.Presence = "online"
			}
			if member.Kind().Executes() {
				h.Readiness = "unavailable"
				if h.Presence == "online" && fleet.Live(id) {
					h.Readiness = "ready"
				}
			}
		}
		out[id] = h
	}
	return out
}

func preflight(v cluster.View, st *control.State, j *control.Job, f control.Fleet, now int64) control.PreflightReport {
	// A registration alone is not proof of current reachability. Sources
	// need a heartbeat but do not need a working GPU or a compute role.
	online := control.Fleet{}
	for id, h := range nodeHealth(v, f, now) {
		if h.Presence == "online" {
			online[id] = f[id]
		}
	}
	report := control.PreflightReport{Nodes: map[string]control.NodeCheck{}}
	for id := range online {
		if v.Network.Nodes[id].Kind().Executes() {
			report.Nodes[id] = st.PreflightNode(j, id, online)
		}
	}
	return report
}

func (s *server) action(w http.ResponseWriter, r *http.Request) {
	var a control.Action
	if !readJSON(w, r, &a) {
		return
	}
	if r.URL.Path == "/v1/check" && a.Kind != "submit" {
		http.Error(w, "check requires a submission", 400)
		return
	}
	for {
		v, err := s.read(r.Context())
		if err != nil {
			readError(w, err)
			return
		}
		st, err := control.Decode(v.State)
		if err != nil {
			writeAPIError(w, err, 500)
			return
		}
		_, replay := st.Requests[a.RequestID]
		if !replay && (a.Kind == "publish" || a.Kind == "retry-publish") {
			if j, _ := control.ResolveJob(st.Jobs, a.Job); j != nil && j.Latest() != nil && v.Network.Nodes[j.Latest().Node].Phase != cluster.Active {
				http.Error(w, "output node is no longer a member", 409)
				return
			}
		}
		if replay && r.URL.Path == "/v1/check" {
			http.Error(w, "check requires a fresh request ID", 409)
			return
		}
		if !replay && a.Kind == "retry-cancel" {
			j, _ := control.ResolveJob(st.Jobs, a.Job)
			if j != nil && j.Latest() != nil {
				if _, live := v.Active[j.Latest().Node]; !live {
					http.Error(w, "cannot confirm running attempt", 409)
					return
				}
			}
		}
		var j *control.Job
		if a.Kind == "node-policy" {
			f, readErr := fleet(v, st)
			if readErr != nil {
				http.Error(w, readErr.Error(), 500)
				return
			}
			if !replay && a.Node != nil && a.Node.StorageLimit != nil &&
				(v.Network.Nodes[a.Node.ID].Phase != cluster.Active || !v.Confirmed(a.Node.ID, time.Now().UnixMilli()) || f[a.Node.ID].TransferUnavailable) {
				writeAPIError(w, errors.New("choose a confirmed online storage node"), 409)
				return
			}
			err = st.ApplyNodePolicy(a, f)
		} else {
			j, err = st.Apply(a)
		}
		if err != nil {
			writeAPIError(w, err, 409)
			return
		}
		if r.URL.Path == "/v1/check" {
			f, err := fleet(v, st)
			if err != nil {
				writeAPIError(w, err, 500)
				return
			}
			report := preflight(v, st, j, f, time.Now().UnixMilli())
			if r.URL.Query().Get("details") == "1" {
				respond(w, report)
			} else {
				respond(w, report.Messages())
			}
			return
		}
		data, err := json.Marshal(st)
		if err != nil {
			writeAPIError(w, err, 500)
			return
		}
		if a.Node != nil {
			if !replay {
				err = s.session.RecordNodeEdit(r.Context(), v, data, a.Node.ID)
			}
		} else {
			err = s.session.Record(r.Context(), v, data)
		}
		if errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			readError(w, err)
			return
		}
		if a.Node != nil {
			respond(w, st.NodePolicies[a.Node.ID])
		} else {
			respond(w, j)
		}
		return
	}
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if !identity.ValidName(id) || err != nil || offset < 0 {
		http.Error(w, "invalid command ID or offset", 400)
		return
	}
	data, next, err := s.executor.Backend.LogsForCommand(id, offset)
	if err != nil {
		writeAPIError(w, err, 404)
		return
	}
	respond(w, api.Log{Data: data, Next: next})
}
