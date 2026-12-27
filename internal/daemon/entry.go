package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/identity"
	"gdac/internal/scheduler"
)

type entryView struct {
	Gateways map[string]string
	Retired  bool
}

// Only the heartbeat session comes from the device. Build its non-compute
// registration here, so a relay cannot advertise hardware or job results.
func (s *server) entryRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "node-")
	if !ok || !identity.ValidName(id) {
		http.Error(w, "entry certificate required", 403)
		return
	}
	var session string
	switch r.URL.Path {
	case "/v1/entry/poll":
		if !readJSON(w, r, &session) {
			return
		}
		if !identity.ValidName(session) {
			http.Error(w, "invalid session", 400)
			return
		}
	case "/v1/entry/leave":
	default:
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	for {
		v, err := s.read(ctx)
		if err != nil {
			readError(w, err)
			return
		}
		p, ok := v.Network.Nodes[id]
		if !ok || p.Kind() != cluster.Entry {
			http.Error(w, "entry membership required", 403)
			return
		}
		if p.Phase == cluster.Removed {
			respond(w, entryView{Retired: true})
			return
		}
		if p.Phase != cluster.Active {
			http.Error(w, "inactive entry", 403)
			return
		}
		_, pending := v.Network.Tickets[id]
		leave := r.URL.Path == "/v1/entry/leave"
		if leave || pending {
			if leave {
				st, e := control.Decode(v.State)
				if e != nil {
					readError(w, e)
					return
				}
				if e = retire(st, &v.Network, id); e != nil {
					http.Error(w, e.Error(), 409)
					return
				}
			}
			delete(v.Network.Tickets, id)
			err = s.session.UpdateNetwork(ctx, v)
			if err == nil {
				if leave {
					respond(w, true)
					return
				}
				continue
			}
		} else {
			info, _ := json.Marshal(control.Facts{Session: session, Hardware: scheduler.Node{ID: id, Unavailable: "no compute role"}})
			err = s.session.RecordRemote(ctx, v, id, info, v.State)
		}
		if errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			readError(w, err)
			return
		}
		respond(w, entryView{Gateways: v.Network.Gateways()})
		return
	}
}

func (s *server) entryTick(ctx context.Context) error {
	var reply entryView
	if err := s.entry.Call(ctx, "", "/v1/entry/poll", s.boot, &reply); err != nil {
		return err
	}
	if reply.Retired {
		return cluster.ErrRetired
	}
	s.entry.RememberGateways(reply.Gateways)
	return nil
}

// A relay only tunnels bytes to a known voter API. The inner TLS connection
// authenticates the original client and the chosen voter to each other.
func (s *server) relay(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutPrefix(r.URL.Path, "/v1/relay/")
	if !ok || !identity.ValidName(id) || r.Method != http.MethodPost || r.ContentLength != 0 ||
		!strings.HasPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "cli-") {
		http.Error(w, "entry accepts only client tunnels", 403)
		return
	}
	dst, err := url.Parse(s.entry.Gateway(id))
	if err != nil || dst.Scheme != "https" || dst.Host == "" {
		http.Error(w, "unknown voter", 403)
		return
	}
	upstream, err := net.DialTimeout("tcp", dst.Host, 2*time.Second)
	if err != nil {
		http.Error(w, "voter unavailable", 503)
		return
	}
	defer upstream.Close()
	client, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	limit := time.Now().Add(2 * time.Minute)
	client.SetDeadline(limit)
	upstream.SetDeadline(limit)
	if _, err = io.WriteString(client, api.RelayReady); err != nil {
		return
	}
	go func() { _, _ = io.Copy(upstream, client); upstream.Close() }()
	_, _ = io.Copy(client, upstream)
}
