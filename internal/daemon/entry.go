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

// The voter constructs Entry registrations. Unlike a worker poll, this
// request cannot advertise hardware, preparations or execution evidence.
type entryPoll struct {
	Session string
	storageReports
}

func (s *server) entryRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "node-")
	if !ok || !identity.ValidName(id) {
		http.Error(w, "entry certificate required", 403)
		return
	}
	var poll entryPoll
	path := r.URL.Path
	switch path {
	case "/v1/entry/sync":
		if !readJSON(w, r, &poll) {
			return
		}
	case "/v1/entry/poll", "/v1/entry/view":
		// Older relay-only daemons send a bare session on /poll.
		if !readJSON(w, r, &poll.Session) {
			return
		}
	case "/v1/entry/leave":
	default:
		http.NotFound(w, r)
		return
	}
	if path != "/v1/entry/leave" && !identity.ValidName(poll.Session) {
		http.Error(w, "invalid session", 400)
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
			respond(w, remoteView{Retired: true})
			return
		}
		if p.Phase != cluster.Active {
			http.Error(w, "inactive entry", 403)
			return
		}
		_, pending := v.Network.Tickets[id]
		leave := path == "/v1/entry/leave"
		if leave || (pending && path != "/v1/entry/view") {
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
			if err = s.session.UpdateNetwork(ctx, v); errors.Is(err, cluster.ErrConflict) {
				continue
			}
			if err != nil {
				readError(w, err)
				return
			}
			if leave {
				respond(w, true)
				return
			}
			continue
		}

		var current control.Facts
		if active, ok := v.Active[id]; ok {
			if err := json.Unmarshal(active.Data, &current); err != nil || current.Session != poll.Session {
				http.Error(w, "entry session still active", 409)
				return
			}
		}
		var reply remoteView
		data := v.State
		if path == "/v1/entry/poll" {
			reply.Gateways = v.Network.Gateways()
		} else {
			st, e := control.Decode(v.State)
			if e != nil {
				readError(w, e)
				return
			}
			if path == "/v1/entry/view" {
				if !current.StorageOps || pending {
					http.Error(w, "inactive entry storage session", 403)
					return
				}
				respond(w, storageView(st, v, id, ""))
				return
			}
			// Do not rewrite the control record for idle relay heartbeats.
			if poll.storageReports.apply(st, id, poll.Session) {
				if data, err = json.Marshal(st); err != nil {
					readError(w, err)
					return
				}
			}
			reply = storageView(st, v, id, poll.Session)
		}
		info, _ := json.Marshal(control.Facts{
			Session: poll.Session, Ephemeral: true, StorageOps: path == "/v1/entry/sync",
			Hardware: scheduler.Node{ID: id, Unavailable: "no compute role"},
		})
		err = s.session.RecordRemote(ctx, v, id, info, data)
		if errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			readError(w, err)
			return
		}
		respond(w, reply)
		return
	}
}

func (s *server) entryTick(parent, ctx context.Context) error {
	var reply remoteView
	poll := entryPoll{Session: s.facts.Session, storageReports: s.pending.storageReports}
	if err := s.entry.Call(ctx, "", "/v1/entry/sync", poll, &reply); err != nil {
		return err
	}
	if reply.Retired {
		return cluster.ErrRetired
	}
	s.entry.RememberGateways(reply.Gateways)
	s.remoteStorageTick(parent, reply)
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
