package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"gdac/internal/diagnostic"
	client "go.etcd.io/etcd/client/v3"
)

const networkKey = prefix + "network"
const (
	Active   = "active"
	Invited  = "invited"
	Adding   = "adding"
	Learner  = "learner"
	Removing = "removing"
	Removed  = "removed"
)

// Role separates execution eligibility from membership of the voting group.
type Role string

const (
	Compute Role = "compute"
	Worker  Role = "worker"
	Voter   Role = "voter"
	Entry   Role = "entry"
)

func (r Role) Votes() bool    { return r == Compute || r == Voter }
func (r Role) Executes() bool { return r == Compute || r == Worker }

func (p Participant) Kind() Role {
	if p.Role != "" {
		return p.Role
	}
	// Older directories have only the voting member descriptor.
	if p.Compute != nil {
		return Compute
	}
	return Entry
}

type Participant struct {
	ForgottenAt int64  `json:"forgotten_at,omitempty"`
	Access      Access `json:"access"`
	Role        Role   `json:"role,omitempty"`
	// Compute is the voting member descriptor. Keep the legacy wire name.
	API     string  `json:"api"`
	Compute *Member `json:"compute,omitempty"`
	Phase   string  `json:"phase"`
}

// Enrollment holds only sealed leaf credentials. The decryption key travels
// separately, in a short-lived private invitation.
type Enrollment struct {
	// Port is set only for invitations whose Host is bound at redemption.
	Port          int           `json:"port,omitempty"`
	EndpointCerts EndpointCerts `json:"endpoint_certs,omitzero"`
	Issuer        string        `json:"issuer,omitempty"`
	Fingerprint   string        `json:"fingerprint"`
	Expires       int64         `json:"expires"`
	Sealed        []byte        `json:"sealed"`
	Claim         string        `json:"claim,omitempty"`
}

type EndpointCerts struct {
	API     []byte `json:"api,omitempty"`
	Control []byte `json:"control,omitempty"`
}

type Network struct {
	RecoveryHash string                 `json:"recovery_hash,omitempty"`
	Nodes        map[string]Participant `json:"nodes"`
	Tickets      map[string]Enrollment  `json:"tickets,omitempty"`
}

func (n Network) Endpoints() map[string]string {
	result := map[string]string{}
	for id, p := range n.Nodes {
		if p.Phase == Active {
			result[id] = p.API
		}
	}
	return result
}

// Gateways is the subset trusted to authorize client and node requests.
func (n Network) Gateways() map[string]string {
	out := n.Endpoints()
	for id := range out {
		if !n.Nodes[id].Kind().Votes() {
			delete(out, id)
		}
	}
	return out
}

func (n Network) Voters() []Member {
	var members []Member
	for _, id := range slices.Sorted(maps.Keys(n.Nodes)) {
		p := n.Nodes[id]
		if p.Compute != nil && (p.Phase == Active || p.Phase == Learner) {
			members = append(members, *p.Compute)
		}
	}
	return members
}

func (n Network) Changing() string {
	for id, p := range n.Nodes {
		switch p.Phase {
		case Adding, Learner, Removing:
			return id
		}
	}
	return ""
}

func (s *Store) InitNetwork(ctx context.Context, n Network) error {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	_, err = s.kv.Txn(ctx).If(client.Compare(client.Version(networkKey), "=", 0)).Then(client.OpPut(networkKey, string(data))).Commit()
	return err
}

// Recheck the job state too: an assignment or transfer could have been
// authorized since a removal was checked.
func (s *Session) UpdateNetwork(ctx context.Context, v View) error {
	data, err := json.Marshal(v.Network)
	if err != nil {
		return err
	}
	r, err := s.store.kv.Txn(ctx).If(s.live(), client.Compare(client.ModRevision(networkKey), "=", v.NetworkRev), client.Compare(client.ModRevision(stateKey), "=", v.Revision)).Then(client.OpPut(networkKey, string(data))).Commit()
	if err != nil {
		return err
	}
	if !r.Succeeded {
		return ErrConflict
	}
	return nil
}

// Forget commits the membership change and its consequences as one decision.
// Fence the absence of a lease in the transaction, not just in the preview.
func (s *Session) Forget(ctx context.Context, v View, id string, state []byte) error {
	data, err := json.Marshal(v.Network)
	if err != nil {
		return err
	}
	r, err := s.store.kv.Txn(ctx).If(s.live(),
		client.Compare(client.ModRevision(networkKey), "=", v.NetworkRev),
		client.Compare(client.ModRevision(stateKey), "=", v.Revision),
		client.Compare(client.Version(activePrefix+id), "=", 0),
	).Then(client.OpPut(networkKey, string(data)), client.OpPut(stateKey, string(state))).Commit()
	if err != nil {
		return diagnostic.Wrap("result_unknown", err)
	}
	if !r.Succeeded {
		return ErrConflict
	}
	return nil
}

// Advance at most one membership change. Recover lost etcd replies by looking
// up the reserved peer URL before doing anything. MemberPromote itself checks
// that the learner has caught up with the current leader.
func (s *Session) Advance(ctx context.Context, v View) error {
	id := v.Network.Changing()
	if id == "" || id == s.store.id {
		return nil
	}
	p := v.Network.Nodes[id]
	kv := s.store.kv
	list, err := kv.MemberList(ctx)
	if err != nil {
		return err
	}
	var mid uint64
	var learner, started bool
	for _, m := range list.Members {
		if p.Compute != nil && slices.Contains(m.PeerURLs, p.Compute.Peer) {
			if m.Name != "" && m.Name != id {
				return fmt.Errorf("unexpected member %s at %s", m.Name, p.Compute.Peer)
			}
			mid, learner, started = m.ID, m.IsLearner, m.Name == id
		}
	}
	// A stale observer must never re-add a retired peer.
	latest, err := kv.Get(ctx, networkKey, client.WithKeysOnly())
	if err != nil {
		return err
	}
	if len(latest.Kvs) != 1 || latest.Kvs[0].ModRevision != v.NetworkRev {
		return ErrConflict
	}
	switch p.Phase {
	case Adding:
		if mid == 0 {
			if _, err = kv.MemberAddAsLearner(ctx, []string{p.Compute.Peer}); err != nil {
				return err
			}
		}
		p.Phase = Learner
	case Learner:
		if !started {
			return nil
		}
		if learner {
			if _, err = kv.MemberPromote(ctx, mid); err != nil {
				return err
			}
		}
		p.Phase = Active
	case Removing:
		if mid != 0 {
			if _, err = kv.MemberRemove(ctx, mid); err != nil {
				return err
			}
		}
		p.Phase = Removed
	}
	v.Network.Nodes[id] = p
	return s.UpdateNetwork(ctx, v)
}

var ErrRetired = errors.New("node removed from network")

func (s *Store) WaitForPromotion(ctx context.Context) error {
	if s.server == nil {
		return nil
	}
	select {
	case <-s.server.Server.ReadyNotify():
	case <-ctx.Done():
		return ctx.Err()
	case <-s.server.Server.StopNotify():
		return ErrRetired
	}
	if !s.server.Server.IsLearner() {
		return nil
	}
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.server.Server.StopNotify():
			return ErrRetired
		case <-t.C:
			if !s.server.Server.IsLearner() {
				return nil
			}
		}
	}
}

func (s *Store) Stopped() <-chan struct{} {
	if s.server == nil {
		return nil
	}
	return s.server.Server.StopNotify()
}
