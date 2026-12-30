package daemon

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strings"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/identity"
)

type clientGrant struct {
	id    string
	level cluster.Access
}
type grantKey struct{}

var errDenied = errors.New("access denied")

func caller(ctx context.Context) string {
	g, _ := ctx.Value(grantKey{}).(clientGrant)
	return g.id
}

// Always repeat authorization against the same network revision used by
// the write. A retry after losing a CAS must not carry stale privileges.
func (s *server) read(ctx context.Context) (cluster.View, error) {
	v, err := s.db.Read(ctx)
	if err != nil {
		return v, err
	}
	p, ok := v.Network.Nodes[s.cfg.ID]
	if !ok || p.Phase != cluster.Active || !p.Kind().Votes() {
		return v, cluster.ErrRetired
	}
	if g, ok := ctx.Value(grantKey{}).(clientGrant); ok && !v.Network.Allows(g.id, g.level) {
		return cluster.View{}, errDenied
	}
	return v, nil
}

func readError(w http.ResponseWriter, err error) {
	if errors.Is(err, errDenied) {
		writeAPIError(w, err, http.StatusForbidden)
		return
	}
	writeAPIError(w, err, http.StatusServiceUnavailable)
}

// The TLS handshake authenticates the device. Never trust a caller header,
// a cached client-side role or a node service certificate as a CLI identity.
func (s *server) require(level cluster.Access, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cn := r.TLS.PeerCertificates[0].Subject.CommonName
		id, ok := strings.CutPrefix(cn, "cli-")
		if !ok || !identity.ValidName(id) {
			http.Error(w, "device client certificate required", 403)
			return
		}
		ctx := context.WithValue(r.Context(), grantKey{}, clientGrant{id, level})
		remote := s.worker
		if s.entry != nil {
			remote = s.entry
		}
		if remote != nil {
			// Logs and outputs are served by their owner. Detached workers
			// must get a fresh authorization from a voter before each read.
			var allow bool
			path := "/v1/worker/authorize"
			if r.URL.Path == "/v1/package-roots" || r.URL.Path == "/v1/storage-usage" {
				path = "/v1/worker/authorize-roots"
			}
			if err := remote.Call(ctx, "", path, id, &allow); err != nil {
				http.Error(w, "cannot confirm client access", 503)
				return
			}
			if !allow {
				http.Error(w, "operator access required", 403)
				return
			}
		} else if _, err := s.read(ctx); err != nil {
			if errors.Is(err, errDenied) {
				log.Printf("access denied: client=%q path=%q required=%q", id, r.URL.Path, level)
			}
			readError(w, err)
			return
		}
		next(w, r.WithContext(ctx))
	}
}

func changeAccess(n *cluster.Network, change config.ChangeAccess) error {
	p, ok := n.Nodes[change.Node]
	if !ok || p.Phase != cluster.Active || !change.Access.Valid() {
		return errors.New("expected active member and valid access level")
	}
	if p.Access == cluster.Admin && change.Access != cluster.Admin {
		// An old invitation must not become valid again after re-promotion.
		for id, t := range n.Tickets {
			if t.Issuer == change.Node && n.Nodes[id].Phase == cluster.Invited {
				delete(n.Tickets, id)
				m := n.Nodes[id]
				m.Phase = cluster.Removed
				m.Access = cluster.None
				n.Nodes[id] = m
			}
		}
	}
	p.Access = change.Access
	n.Nodes[change.Node] = p
	return nil
}

func recoverAccess(n *cluster.Network, id string, r config.Recovery) error {
	sum := config.Fingerprint([]byte(r.Code))
	_, err := hex.DecodeString(r.NextHash)
	if len(r.Code) != 64 || len(r.NextHash) != 64 || err != nil || r.NextHash != strings.ToLower(r.NextHash) ||
		r.NextHash == sum || subtle.ConstantTimeCompare([]byte(n.RecoveryHash), []byte(sum)) != 1 {
		return errors.New("invalid or already used recovery code")
	}
	if err := changeAccess(n, config.ChangeAccess{Node: id, Access: cluster.Admin}); err != nil {
		return err
	}
	n.RecoveryHash = r.NextHash
	return nil
}
