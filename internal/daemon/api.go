package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/identity"
)

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("API response failed: %s", err)
	}
}
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		http.Error(w, err.Error(), 400)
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
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("GET /v1/logs/{id}", s.logs)
	mux.HandleFunc("POST /v1/actions", s.action)
	mux.HandleFunc("POST /v1/check", s.action)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.PeerCertificates[0].Subject.CommonName != "operator" {
			log.Printf("denied %s %q from %s", r.Method, r.URL.Path, r.RemoteAddr)
			http.Error(w, "operator identity required", 403)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	v, err := s.db.Read(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	st, err := control.Decode(v.State)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	f, err := fleet(v)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	p, err := st.Preview(f)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	respond(w, api.Status{Leader: v.Leader, Term: v.Term, Jobs: st.Jobs, Fleet: f, Plan: p})
}

func (s *server) action(w http.ResponseWriter, r *http.Request) {
	var a control.Action
	if !readJSON(w, r, &a) {
		return
	}
	for {
		v, err := s.db.Read(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		st, err := control.Decode(v.State)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if old, ok := st.Requests[a.RequestID]; !ok && a.Kind == "retry-cancel" {
			j := st.Jobs[a.Job]
			if j != nil && j.Latest() != nil {
				if _, live := v.Active[j.Latest().Node]; !live {
					http.Error(w, "cannot confirm running attempt", 409)
					return
				}
			}
		} else if ok && old.Job == "" {
			http.Error(w, "invalid receipt", 409)
			return
		}
		j, err := st.Apply(a)
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		if r.URL.Path == "/v1/check" {
			if a.Kind != "submit" {
				http.Error(w, "check requires a submission", 400)
				return
			}
			f, err := fleet(v)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			report := map[string]string{}
			for id, n := range f {
				if n.Hardware.Unavailable != "" {
					report[id] = n.Hardware.Unavailable
					continue
				}
				if j.Spec.Requires.Node.ID != "" && j.Spec.Requires.Node.ID != id {
					report[id] = "node does not match"
					continue
				}
				report[id] = fmt.Sprintf("unverified: %s environment and %d input packages", j.Spec.Environment.Runtime, len(j.Spec.Requires.Packages))
			}
			respond(w, report)
			return
		}
		data, err := json.Marshal(st)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		err = s.session.Record(r.Context(), v, data)
		if errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		respond(w, j)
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
		http.Error(w, err.Error(), 404)
		return
	}
	respond(w, api.Log{Data: data, Next: next})
}
