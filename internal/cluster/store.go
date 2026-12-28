// Package cluster maintains a replicated control record and ephemeral
// node registrations. All decisions use linearizable reads and conditional
// writes. Only the scheduling leader may approve new commands.
package cluster

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gdac/internal/diagnostic"
	"gdac/internal/identity"
	"go.etcd.io/etcd/client/pkg/v3/transport"
	client "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
	"go.etcd.io/etcd/server/v3/embed"
	"go.uber.org/zap"
)

const (
	prefix          = "/gdac/v1/"
	leaderKey       = prefix + "leader"
	stateKey        = prefix + "state"
	activePrefix    = prefix + "active/"
	heartbeatPrefix = prefix + "heartbeat/"
)

var (
	ErrConflict  = errors.New("cluster state changed, reload before retrying")
	ErrNotLeader = errors.New("not the current scheduling leader")
	ErrNoSession = errors.New("node registration expired")
)

// Only compute and voter nodes are members of the control store.
type Member struct {
	ID     string `json:"id"`
	Peer   string `json:"peer"`
	Client string `json:"client"`
}

type Config struct {
	Existing bool           `json:"existing,omitempty"`
	ID       string         `json:"id"`
	Token    string         `json:"token"`
	Dir      string         `json:"dir"`
	Control  identity.Files `json:"control"`
	Members  []Member       `json:"members"`
}

func (c Config) Validate() error {
	if !identity.ValidName(c.ID) || c.Token == "" || c.Dir == "" || len(c.Members) == 0 {
		return errors.New("missing node ID, cluster token, directory or voters")
	}
	seen := map[string]bool{}
	for _, m := range c.Members {
		if !identity.ValidName(m.ID) || seen[m.ID] {
			return fmt.Errorf("invalid or duplicate voter %q", m.ID)
		}
		seen[m.ID] = true
		for _, s := range []string{m.Peer, m.Client} {
			u, err := url.Parse(s)
			if err != nil || u.Scheme != "https" || !ValidHost(u.Hostname()) || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || seen[s] {
				return fmt.Errorf("invalid or duplicate HTTPS endpoint for %s", m.ID)
			}
			seen[s] = true
		}
	}
	if !seen[c.ID] {
		return errors.New("control store requires local voting membership")
	}
	return nil
}

// Open starts the local voter. It returns before the cluster
// is ready so members can start in any order, including on one host.
func Open(c Config) (*Store, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	conf, err := c.Control.TLS()
	if err != nil {
		return nil, err
	}
	if !identity.ControlMatches(conf.Certificates[0].Leaf, c.ID) {
		return nil, errors.New("control identity does not match node ID")
	}
	s := &Store{id: c.ID}
	var initial, voters []string
	var local Member
	for _, m := range c.Members {
		initial = append(initial, m.ID+"="+m.Peer)
		voters = append(voters, m.ID)
		if m.ID == c.ID {
			local = m
		}
	}
	cfg := embed.NewConfig()
	cfg.Name, cfg.Dir = c.ID, c.Dir
	cfg.InitialClusterToken = c.Token
	if c.Existing {
		cfg.ClusterState = embed.ClusterStateFlagExisting
	}
	cfg.InitialCluster = strings.Join(initial, ",")
	peer, _ := url.Parse(local.Peer)
	api, _ := url.Parse(local.Client)
	ip, err := ListenIP(peer.Hostname())
	if err != nil {
		return nil, err
	}
	if peer.Hostname() != api.Hostname() {
		return nil, errors.New("local control addresses must use the same host")
	}
	cfg.ListenPeerUrls = []url.URL{listenURL(*peer, ip)}
	cfg.AdvertisePeerUrls = []url.URL{*peer}
	cfg.ListenClientUrls = []url.URL{listenURL(*api, ip)}
	cfg.AdvertiseClientUrls = []url.URL{*api}
	cfg.ClientTLSInfo = transport.TLSInfo{
		CertFile: c.Control.Cert, KeyFile: c.Control.Key, TrustedCAFile: c.Control.CA,
		ClientCertAuth: true, MinVersion: tls.VersionTLS13, CRLFile: c.Control.CRL,
	}
	cfg.PeerTLSInfo = cfg.ClientTLSInfo
	cfg.PeerTLSInfo.AllowedCNs = append(voters, identity.ComputeCN)
	cfg.EnableGRPCGateway = false
	cfg.LogLevel = "error"
	cfg.ZapLoggerBuilder = embed.NewZapLoggerBuilder(s.logger())
	cfg.AutoCompactionMode = "periodic"
	cfg.AutoCompactionRetention = "1h"
	s.server, err = embed.StartEtcd(cfg)
	if err != nil {
		return nil, err
	}
	// A partitioned member must not treat its own stale cache as a
	// majority. Its local etcd endpoint must complete each transaction.
	s.kv, err = client.New(client.Config{Endpoints: []string{local.Client}, TLS: conf, DialTimeout: 3 * time.Second, Logger: zap.NewNop()})
	if err != nil {
		if s.server != nil {
			s.server.Close()
		}
		return nil, err
	}
	return s, nil
}

type Store struct {
	closing atomic.Bool
	id      string
	server  *embed.Etcd
	kv      *client.Client
}

func (s *Store) Voter() bool { return s.server != nil }
func (s *Store) Close() {
	s.closing.Store(true)
	s.kv.Close()
	if s.server != nil {
		s.server.Close()
	}
}

type Session struct {
	store *Store
	lease *concurrency.Session
	mu    sync.Mutex
}

// Register ties presence to a lease. It never overwrites another instance of
// the same node. Keep ctx alive until the daemon stops or the lease expires.
func (s *Store) Register(ctx context.Context, ttl int, info []byte) (*Session, error) {
	if ttl < 2 {
		return nil, errors.New("node lease must be at least two seconds")
	}
	// A forgotten voter must not re-register between the administrative
	// decision and removal of its underlying voting member.
	network, err := s.kv.Get(ctx, networkKey)
	if err != nil {
		return nil, err
	}
	var revision int64
	if len(network.Kvs) > 0 {
		var n Network
		if err := json.Unmarshal(network.Kvs[0].Value, &n); err != nil {
			return nil, err
		}
		if n.Nodes[s.id].ForgottenAt != 0 {
			return nil, ErrRetired
		}
		revision = network.Kvs[0].ModRevision
	}
	lease, err := concurrency.NewSession(s.kv, concurrency.WithTTL(ttl), concurrency.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	k := activePrefix + s.id
	res, err := s.kv.Txn(ctx).If(client.Compare(client.ModRevision(networkKey), "=", revision), client.Compare(client.Version(k), "=", 0)).
		Then(client.OpPut(k, string(info), client.WithLease(lease.Lease()))).Commit()
	if err != nil || !res.Succeeded {
		lease.Orphan()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("node %s is already registered", s.id)
	}
	return &Session{store: s, lease: lease}, nil
}

func (s *Session) Done() <-chan struct{} { return s.lease.Done() }

// Close is also called after the daemon context has been cancelled. Give
// just this process's registration a bounded, independent revoke attempt.
// Jobs and grants are persisted separately and do not use this lease.
func (s *Session) Close() error {
	s.lease.Orphan()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := s.store.kv.Revoke(ctx, s.lease.Lease())
	return err
}

func (s *Session) live() client.Cmp {
	return client.Compare(client.LeaseValue(activePrefix+s.store.id), "=", s.lease.Lease())
}

// Campaign competes for a single leased key. Its creation revision fences
// old leaders, even after the same node wins a second election.
func (s *Session) Campaign(ctx context.Context) (bool, error) {
	if !s.store.Voter() {
		return false, ErrNotLeader
	}
	res, err := s.store.kv.Txn(ctx).If(s.live(), client.Compare(client.Version(leaderKey), "=", 0)).
		Then(client.OpPut(leaderKey, s.store.id, client.WithLease(s.lease.Lease()))).Commit()
	if err != nil {
		return false, err
	}
	return res.Succeeded, nil
}

func (s *Session) Publish(ctx context.Context, info []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.store.kv.Txn(ctx).If(s.live()).
		Then(client.OpPut(activePrefix+s.store.id, string(info), client.WithLease(s.lease.Lease()))).Commit()
	if err != nil {
		return err
	}
	if !res.Succeeded {
		return ErrNoSession
	}
	return nil
}

type Presence struct {
	lease    client.LeaseID
	Data     []byte
	revision int64
}

type View struct {
	Network    Network
	NetworkRev int64
	Leader     string
	Term       int64
	Revision   int64
	State      []byte
	Active     map[string]Presence
	raftTerm   uint64
	beats      map[string]heartbeat
}

func (s *Store) Read(ctx context.Context) (View, error) {
	r, err := s.kv.Get(ctx, prefix, client.WithPrefix())
	if err != nil {
		return View{}, err
	}
	v := View{Active: map[string]Presence{}, raftTerm: r.Header.RaftTerm, beats: map[string]heartbeat{}}
	for _, kv := range r.Kvs {
		k := string(kv.Key)
		switch k {
		case leaderKey:
			v.Leader, v.Term = string(kv.Value), kv.CreateRevision
		case networkKey:
			v.NetworkRev = kv.ModRevision
			if err := json.Unmarshal(kv.Value, &v.Network); err != nil {
				return View{}, err
			}
		case stateKey:
			v.Revision, v.State = kv.ModRevision, kv.Value
		default:
			if id, ok := strings.CutPrefix(k, activePrefix); ok {
				v.Active[id] = Presence{Data: kv.Value, revision: kv.ModRevision, lease: client.LeaseID(kv.Lease)}
			} else if id, ok := strings.CutPrefix(k, heartbeatPrefix); ok {
				var b heartbeat
				if json.Unmarshal(kv.Value, &b) == nil {
					b.lease = client.LeaseID(kv.Lease)
					v.beats[id] = b
				}
			}
		}
	}
	if v.NetworkRev != 0 {
		for id := range v.Active {
			if v.Network.Nodes[id].Phase != Active {
				delete(v.Active, id)
			}
		}
	}
	return v, nil
}

// Commit approves a scheduling decision. The durable state (including grants)
// never inherits a node lease. A missing reply does not imply a failed write.
func (s *Session) Commit(ctx context.Context, v View, state []byte) error {
	if v.Leader != s.store.id || v.Term == 0 || !s.store.Voter() {
		return ErrNotLeader
	}
	conds := []client.Cmp{
		client.Compare(client.CreateRevision(leaderKey), "=", v.Term),
		client.Compare(client.LeaseValue(leaderKey), "=", s.lease.Lease()),
	}
	for _, id := range slices.Sorted(maps.Keys(v.Active)) {
		conds = append(conds, client.Compare(client.ModRevision(activePrefix+id), "=", v.Active[id].revision))
	}
	return s.cas(ctx, v, state, conds)
}

// Record accepts user intents and observed facts. It must never issue a grant.
func (s *Session) Record(ctx context.Context, v View, state []byte) error {
	return s.cas(ctx, v, state, nil)
}

// RecordNodeEdit also fences the observed target registration. A concurrent
// sample causes a retry. A new session requires a fresh operator decision.
func (s *Session) RecordNodeEdit(ctx context.Context, v View, state []byte, id string) error {
	p, ok := v.Active[id]
	if !ok {
		return ErrNoSession
	}
	return s.cas(ctx, v, state, []client.Cmp{
		client.Compare(client.ModRevision(activePrefix+id), "=", p.revision),
	})
}

func (s *Session) cas(ctx context.Context, v View, state []byte, conds []client.Cmp) error {
	if v.NetworkRev != 0 && v.Network.Nodes[s.store.id].Phase != Active {
		return ErrRetired
	}
	conds = append(conds, s.live(), client.Compare(client.ModRevision(networkKey), "=", v.NetworkRev), client.Compare(client.ModRevision(stateKey), "=", v.Revision))
	r, err := s.store.kv.Txn(ctx).If(conds...).Then(client.OpPut(stateKey, string(state))).Commit()
	if err != nil {
		// The transaction may have committed before its reply was lost.
		return diagnostic.Wrap("result_unknown", err)
	}
	if !r.Succeeded {
		return ErrConflict
	}
	return nil
}

// RecordRemote attaches a non-voting registration to its own short lease. An API
// gateway can disappear without withdrawing the remote session. The caller
// validates the node certificate and session before applying any evidence.
func (s *Session) RecordRemote(ctx context.Context, v View, id string, facts, state []byte) error {
	p := v.Network.Nodes[id]
	if p.Phase != Active || (p.Kind() != Worker && p.Kind() != Entry) || v.Network.Nodes[s.store.id].Phase != Active {
		return ErrRetired
	}
	kv := s.store.kv
	key := activePrefix + id
	old, live := v.Active[id]
	lease := old.lease
	if !live {
		l, err := kv.Grant(ctx, 6)
		if err != nil {
			return err
		}
		lease = l.ID
	} else {
		if _, err := kv.KeepAliveOnce(ctx, lease); err != nil {
			return err
		}
	}
	var ops []client.Op
	// The gateway, never the remote host, timestamps validated polls. An
	// entry can replace its relay session without waiting for lease expiry.
	now := time.Now().UnixMilli()
	if !live || v.heartbeatDue(id, now) || (p.Kind() == Entry && !bytes.Equal(old.Data, facts)) {
		ops = append(ops, v.heartbeatOp(id, lease, now))
	}
	if !bytes.Equal(old.Data, facts) {
		ops = append(ops, client.OpPut(key, string(facts), client.WithLease(lease)))
	}
	if !bytes.Equal(v.State, state) {
		ops = append(ops, client.OpPut(stateKey, string(state)))
	}
	// A poll without changes already has a linearizable snapshot.
	if len(ops) == 0 {
		return nil
	}
	r, err := kv.Txn(ctx).If(s.live(), client.Compare(client.ModRevision(networkKey), "=", v.NetworkRev),
		client.Compare(client.ModRevision(stateKey), "=", v.Revision),
		client.Compare(client.ModRevision(key), "=", old.revision)).Then(ops...).Commit()
	if err != nil {
		return err
	}
	if !r.Succeeded {
		return ErrConflict
	}
	return nil
}
