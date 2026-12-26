package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
)

// Only the operator can read the directory or stage a membership change.
// Joining clients get their own sealed record, never the ticket table.
func (s *server) network(w http.ResponseWriter, r *http.Request) {
	var admission config.Admission
	var claim config.Claim
	var remove string
	switch r.URL.Path {
	case "/v1/invite":
		if !readJSON(w, r, &admission) {
			return
		}
	case "/v1/join":
		if !readJSON(w, r, &claim) {
			return
		}
	case "/v1/remove":
		if !readJSON(w, r, &remove) {
			return
		}
	}
	for {
		st, v, err := s.state(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		n := &v.Network
		if n.Nodes[s.cfg.ID].Phase != cluster.Active {
			http.Error(w, "endpoint is leaving", 503)
			return
		}
		switch r.URL.Path {
		case "/v1/network":
			respond(w, n.Nodes)
			return
		case "/v1/invite":
			err = invite(n, admission)
		case "/v1/join":
			var welcome *config.Welcome
			welcome, err = redeem(n, claim, config.Fingerprint(r.TLS.PeerCertificates[0].Raw))
			if welcome != nil {
				respond(w, welcome)
				return
			}
		case "/v1/leave":
			err = retire(st, n, s.cfg.ID)
		case "/v1/remove":
			err = retire(st, n, remove)
		}
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		if err = s.session.UpdateNetwork(r.Context(), v); errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		if r.URL.Path == "/v1/join" {
			respond(w, config.Welcome{})
			return
		}
		respond(w, n.Nodes)
		return
	}
}

func invite(n *cluster.Network, a config.Admission) error {
	m, t := a.Machine, a.Ticket
	if err := m.ValidateJoin(); err != nil {
		return err
	}
	if len(t.Fingerprint) != 64 || len(t.Sealed) == 0 || t.Claim != "" || t.Expires <= time.Now().Unix() {
		return errors.New("invalid or expired invitation")
	}
	if old, ok := n.Nodes[m.ID]; ok {
		if old.Phase == cluster.Invited && n.Tickets[m.ID].Fingerprint == t.Fingerprint {
			return nil
		}
		return errors.New("node ID already reserved")
	}
	if err := m.CheckEndpoints(n.Nodes); err != nil {
		return err
	}
	if n.Tickets == nil {
		n.Tickets = map[string]cluster.Enrollment{}
	}
	n.Nodes[m.ID] = m.Participant()
	n.Tickets[m.ID] = t
	return nil
}

func redeem(n *cluster.Network, c config.Claim, fingerprint string) (*config.Welcome, error) {
	t, ok := n.Tickets[c.ID]
	if !ok || len(c.Proof) != 32 || t.Expires <= time.Now().Unix() || t.Fingerprint != fingerprint {
		return nil, errors.New("invalid, expired or consumed invitation")
	}
	proof := config.Fingerprint([]byte(c.Proof))
	p := n.Nodes[c.ID]
	if t.Claim != "" && t.Claim != proof {
		return nil, errors.New("invitation already claimed by another installation")
	}
	switch p.Phase {
	case cluster.Invited:
		if id := n.Changing(); id != "" {
			return nil, fmt.Errorf("membership change in progress for %s", id)
		}
		t.Claim = proof
		n.Tickets[c.ID] = t
		p.Phase = cluster.Adding
		if p.Compute == nil {
			p.Phase = cluster.Active
		}
		n.Nodes[c.ID] = p
		return nil, nil
	case cluster.Adding:
		return &config.Welcome{}, nil
	case cluster.Learner, cluster.Active:
		endpoints := n.Gateways()
		endpoints[c.ID] = p.API
		welcome := &config.Welcome{Sealed: t.Sealed, Endpoints: endpoints}
		if p.Kind() != cluster.Worker {
			welcome.Members = n.Voters()
		}
		return welcome, nil
	default:
		return nil, errors.New("node retired")
	}
}

func retire(st *control.State, n *cluster.Network, id string) error {
	p, ok := n.Nodes[id]
	if !ok {
		return errors.New("unknown node")
	}
	if p.Phase == cluster.Removed || p.Phase == cluster.Removing {
		return nil
	}
	if other := n.Changing(); other != "" && (other != id || p.Phase != cluster.Learner) {
		return fmt.Errorf("membership change in progress for %s", other)
	}
	if p.Compute != nil && p.Phase == cluster.Active && len(n.Voters()) <= 1 {
		return errors.New("cannot remove the last voter")
	}
	if st.Handoffs[id] != nil {
		return errors.New("handoff in progress")
	}
	for _, j := range st.Jobs {
		if a := j.Latest(); a != nil && a.Node == id && (!a.Released || j.Allocation != nil || j.Started && j.Result == "") {
			return fmt.Errorf("node still owns job %s", j.ID)
		}
	}
	for _, t := range st.Catalog.Transfers {
		if !t.Done && (t.Source == id || t.Target == id) {
			return errors.New("transfer in progress")
		}
	}
	for _, p := range st.Catalog.Pruning {
		if p.Target == id || p.Keep == id {
			return errors.New("cleanup in progress")
		}
	}
	delete(n.Tickets, id)
	if p.Compute == nil || p.Phase == cluster.Invited {
		p.Phase = cluster.Removed
	} else {
		p.Phase = cluster.Removing
	}
	n.Nodes[id] = p
	return nil
}
