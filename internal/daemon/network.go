package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
)

// A voter applies client requests against the current membership revision.
// Joining clients get their own sealed record, never the ticket table.
func (s *server) network(w http.ResponseWriter, r *http.Request) {
	var admission config.Admission
	var issue config.InviteRequest
	var ticket config.Invitation
	var claim config.Claim
	var remove string
	var change config.ChangeAccess
	var recovery config.Recovery
	switch r.URL.Path {
	case "/v1/access":
		if !readJSON(w, r, &change) {
			return
		}
	case "/v1/recover":
		if !readJSON(w, r, &recovery) {
			return
		}
	case "/v1/invite":
		if !readJSON(w, r, &issue) {
			return
		}
		if issue.Machine.Role == "" && !issue.Machine.EntryOnly {
			issue.Machine.Role = cluster.Entry
		}
		if err := issue.Machine.ValidateInvitation(); err != nil || issue.Machine.Kind().Votes() != issue.TrustVoter || issue.Lifetime < time.Second || issue.Lifetime > 24*time.Hour || len(issue.RetryKey) != 0 && len(issue.RetryKey) != 32 {
			http.Error(w, "invalid invitation or missing explicit trust for voting member", 400)
			return
		}
	case "/v1/join":
		if !readJSON(w, r, &claim) {
			return
		}
	case "/v1/remove", "/v1/forget":
		if !readJSON(w, r, &remove) {
			return
		}
	}
	for {
		st, v, err := s.state(r.Context())
		if err != nil {
			readError(w, err)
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
			if ticket.ID == "" {
				id, issuer := issue.Machine.ID, caller(r.Context())
				p, exists := n.Nodes[id]
				if exists {
					t := n.Tickets[id]
					if p.Phase != cluster.Invited || t.Issuer != issuer || t.Claim != "" || t.Expires <= time.Now().Unix() || len(issue.RetryKey) == 0 {
						http.Error(w, "node ID already reserved", 409)
						return
					}
				} else if err = issue.Machine.CheckEndpoints(n.Nodes); err != nil {
					writeAPIError(w, err, 409)
					return
				}
				// Only an active voter co-located with its own deployment
				// authority can sign. Never accept a path or a sealed bundle
				// chosen by the client, or send the signing keys to an Admin.
				root := s.signingRoot()
				if root == "" {
					http.Error(w, "signing authority unavailable", 503)
					return
				}
				seeds := config.Client{Default: s.cfg.ID, Endpoints: n.Gateways()}
				ticket, admission, err = config.IssueInvitation(root, s.cfg.Token, issuer, issue, seeds, exists)
				if err != nil {
					http.Error(w, "could not issue invitation, check node ID, original options and issuer archive", 409)
					return
				}
			}
			err = invite(n, admission)
		case "/v1/access":
			err = changeAccess(n, change)
		case "/v1/recover":
			err = recoverAccess(n, caller(r.Context()), recovery)
		case "/v1/join":
			var welcome *config.Welcome
			welcome, err = redeem(n, claim, config.Fingerprint(r.TLS.PeerCertificates[0].Raw), s.signingRoot)
			if errors.Is(err, errNoIssuer) {
				writeAPIError(w, err, http.StatusServiceUnavailable)
				return
			}
			if welcome != nil {
				respond(w, welcome)
				return
			}
		case "/v1/leave":
			err = retire(st, n, s.cfg.ID)
		case "/v1/remove":
			err = retire(st, n, remove)
		case "/v1/forget":
			if n.Nodes[remove].ForgottenAt != 0 {
				respond(w, n.Nodes)
				return
			}
			err = forget(st, &v, remove)
		}
		if err != nil {
			writeAPIError(w, err, 409)
			return
		}
		if r.URL.Path == "/v1/forget" {
			data, e := json.Marshal(st)
			if e != nil {
				writeAPIError(w, e, 500)
				return
			}
			err = s.session.Forget(r.Context(), v, remove, data)
		} else {
			err = s.session.UpdateNetwork(r.Context(), v)
		}
		if errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			readError(w, err)
			return
		}
		if r.URL.Path == "/v1/invite" {
			respond(w, ticket)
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
	if err := m.ValidateInvitation(); err != nil {
		return err
	}
	if (m.Host == "" && t.Port != m.Port) || (m.Host != "" && t.Port != 0) {
		return errors.New("invalid invitation port binding")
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

var errNoIssuer = errors.New("signing authority unavailable, restore the issuing voter and retry")

func (s *server) signingRoot() string {
	root := filepath.Dir(filepath.Dir(s.dir))
	if filepath.Join(root, "nodes", s.cfg.ID) != s.dir || !hasAuthority(root, s.dir) {
		return ""
	}
	return root
}

func redeem(n *cluster.Network, c config.Claim, fingerprint string, signer func() string) (*config.Welcome, error) {
	t, ok := n.Tickets[c.ID]
	if !ok || len(c.Proof) != 32 || t.Expires <= time.Now().Unix() || t.Fingerprint != fingerprint {
		return nil, errors.New("invalid, expired or consumed invitation")
	}
	proof := config.Fingerprint([]byte(c.Proof))
	p := n.Nodes[c.ID]
	if t.Claim != "" && t.Claim != proof {
		return nil, errors.New("invitation already claimed by another installation")
	}
	// Legacy invitations already pin their endpoint. A fresh invitation
	// accepts only the Host. Role, access and port come from the ticket.
	m := config.Machine{ID: c.ID, Host: c.Host, Role: p.Kind(), Access: p.Access, Port: t.Port}
	if t.Port != 0 {
		if err := m.ValidateJoin(); err != nil {
			return nil, err
		}
		if t.Claim != "" && p.API != m.Participant().API {
			return nil, errors.New("cannot change a claimed host")
		}
	} else if c.Host != "" {
		return nil, errors.New("this invitation already specifies the node host")
	}
	switch p.Phase {
	case cluster.Invited:
		if id := n.Changing(); id != "" {
			return nil, fmt.Errorf("membership change in progress for %s", id)
		}
		if t.Port != 0 {
			if t.Claim == "" {
				if err := m.CheckEndpoints(n.Nodes); err != nil {
					return nil, err
				}
				// Reserve Host and proof together before issuing any SAN.
				// This node still has no API or voting privileges.
				t.Claim = proof
				n.Tickets[c.ID] = t
				n.Nodes[c.ID] = m.Participant()
				return nil, nil
			}
			root := signer()
			if root == "" {
				return nil, errNoIssuer
			}
			certs, err := config.BindEndpoints(root, m)
			if err != nil {
				return nil, errors.New("cannot sign node endpoints, check the issuing archive")
			}
			t.EndpointCerts = certs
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
		welcome := &config.Welcome{Sealed: t.Sealed, Endpoints: endpoints, EndpointCerts: t.EndpointCerts}
		if p.Kind().Votes() {
			welcome.Members = n.Voters()
		}
		return welcome, nil
	default:
		return nil, errors.New("node retired")
	}
}

func forget(st *control.State, v *cluster.View, id string) error {
	if v.Network.Nodes[id].Phase != cluster.Active {
		return errors.New("only active members can be forgotten")
	}
	if _, registered := v.Active[id]; registered {
		return errors.New("node must be offline, wait for registration to expire")
	}
	if v.Network.Nodes[id].Access == cluster.Admin {
		another := false
		for other, p := range v.Network.Nodes {
			if other != id && p.Phase == cluster.Active && p.Access == cluster.Admin {
				another = true
				break
			}
		}
		if !another {
			return errors.New("cannot forget the last admin")
		}
	}
	if err := retireMember(st, &v.Network, id, true); err != nil {
		return err
	}
	st.ForgetNode(id)
	return nil
}

func retire(st *control.State, n *cluster.Network, id string) error {
	return retireMember(st, n, id, false)
}

func retireMember(st *control.State, n *cluster.Network, id string, abandon bool) error {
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
	if !abandon {
		if op := st.Storage[id]; op != nil && op.Result == nil {
			return errors.New("remote storage operation in progress")
		}
		if st.Handoffs[id] != nil {
			return errors.New("handoff in progress")
		}
		for _, j := range st.Jobs {
			if a := j.Latest(); a != nil && a.Node == id && (!a.Released || j.Allocation != nil || j.Started && j.Result == "") {
				return fmt.Errorf("node still owns job %s", j.ID)
			}
			if a := j.Latest(); a != nil && a.Node == id {
				for _, pub := range j.Publications {
					if pub.Holds() {
						return fmt.Errorf("resolve pending publication for job %s first", j.ID)
					}
				}
			}
		}
		for _, t := range st.Catalog.Transfers {
			if !t.Done && (t.Source == id || t.Target == id) {
				return errors.New("transfer in progress")
			}
		}
		for _, p := range st.Catalog.Pruning {
			if p.Target == id || p.Keep == id || p.Verifier == id {
				return errors.New("cleanup in progress")
			}
		}
	} else {
		p.ForgottenAt = time.Now().UnixMilli()
	}
	if p.Phase == cluster.Active && p.Access == cluster.Admin {
		if err := changeAccess(n, config.ChangeAccess{Node: id, Access: cluster.None}); err != nil {
			return err
		}
	}
	p.Access = cluster.None
	delete(n.Tickets, id)
	if p.Compute == nil || p.Phase == cluster.Invited {
		p.Phase = cluster.Removed
	} else {
		p.Phase = cluster.Removing
	}
	n.Nodes[id] = p
	return nil
}

// A node directory copied under another deployment must never use that
// deployment's signing authority, even if its path happens to match.
func hasAuthority(root, dir string) bool {
	for _, plane := range []string{"api", "control"} {
		ca := filepath.Join(root, "offline", plane)
		if _, err := os.Stat(filepath.Join(ca, "key.pem")); err != nil {
			return false
		}
		local, err := os.ReadFile(filepath.Join(dir, plane, "ca.pem"))
		if err != nil {
			return false
		}
		issuer, err := os.ReadFile(filepath.Join(ca, "ca.pem"))
		if err != nil || !bytes.Equal(local, issuer) {
			return false
		}
	}
	return true
}
