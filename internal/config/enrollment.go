package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/identity"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// The bootstrap identity authenticates only /v1/join. Keep its encryption
// key out of replicated state and the encrypted node keys out of the invite.
type Leaf struct{ CA, Cert, Key, CRL []byte }
type Invitation struct {
	ID      string `json:"id"`
	Expires int64  `json:"expires"`
	Auth    Leaf   `json:"auth"`
	Seeds   Client `json:"seeds"`
	Key     []byte `json:"key"`
}
type Admission struct {
	Machine Machine            `json:"machine"`
	Ticket  cluster.Enrollment `json:"ticket"`
}
type Claim struct {
	ID    string `json:"id"`
	Proof string `json:"proof"`
}
type Welcome struct {
	Sealed    []byte            `json:"sealed"`
	Members   []cluster.Member  `json:"members"`
	Endpoints map[string]string `json:"endpoints"`
}
type bundle struct {
	Machine      Machine
	Token        string
	API, Control Leaf
}

func Fingerprint(raw []byte) string {
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}
func (m Machine) Participant() cluster.Participant {
	p := cluster.Participant{Role: m.Kind(), API: "https://" + m.Address(0), Phase: cluster.Invited}
	if m.Kind().Votes() {
		p.Compute = &cluster.Member{ID: m.ID, Client: "https://" + m.Address(1), Peer: "https://" + m.Address(2)}
	}
	return p
}
func (m Machine) ValidateJoin() error {
	if !identity.ValidName(m.ID) || len(m.ID) > 91 || net.ParseIP(m.Host) == nil || net.ParseIP(m.Host).IsUnspecified() || m.Port < 1 || m.Port > 65533 || len(m.LinkRoots) > 0 || !m.validRole() || !m.Kind().Executes() && m.Virtual || m.Hardware.Allocations != nil {
		return errors.New("invalid new node ID, IP, role or port")
	}
	return nil
}

func (n Node) Network() cluster.Network {
	if n.Directory != nil {
		return cluster.Network{Nodes: n.Directory}
	}
	d := cluster.Network{Nodes: map[string]cluster.Participant{}}
	for id, endpoint := range n.Endpoints {
		p := cluster.Participant{API: endpoint, Phase: cluster.Active}
		for _, m := range n.Members {
			if m.ID == id {
				p.Compute = &m
			}
		}
		d.Nodes[id] = p
	}
	return d
}

func issueLeaf(root, stage, plane, name, host string, ttl time.Duration, voter bool) (Leaf, error) {
	caDir := filepath.Join(root, "offline", plane)
	ca, err := identity.LoadAuthority(caDir)
	if err != nil {
		return Leaf{}, err
	}
	var hosts []string
	if host != "" {
		hosts = []string{host}
	}
	f, err := ca.IssueFor(stage, name, ttl, voter, hosts...)
	if err != nil {
		return Leaf{}, err
	}
	var leaf Leaf
	for path, b := range map[string]*[]byte{f.Cert: &leaf.Cert, f.Key: &leaf.Key, f.CA: &leaf.CA, identity.In(caDir).CRL: &leaf.CRL} {
		*b, err = os.ReadFile(path)
		if err != nil {
			return Leaf{}, err
		}
	}
	return leaf, nil
}

func (l Leaf) Install(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f := identity.In(dir)
	for path, b := range map[string][]byte{f.Cert: l.Cert, f.Key: l.Key, f.CA: l.CA, f.CRL: l.CRL} {
		if err := local.WriteBytes(path, b); err != nil {
			return err
		}
	}
	_, err := f.TLS()
	return err
}
func (i Invitation) box() (cipher.AEAD, error) {
	if len(i.Key) != 32 {
		return nil, errors.New("invalid invitation key")
	}
	block, err := aes.NewCipher(i.Key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// IssueInvitation signs locally. Store public certificates for future CRLs.
// The staging directory is private and never distributed to a daemon.
func IssueInvitation(root string, m Machine, ttl time.Duration, seeds Client) (Invitation, Admission, error) {
	var i Invitation
	var a Admission
	if err := m.ValidateJoin(); err != nil {
		return i, a, err
	}
	if ttl < time.Second || ttl > 24*time.Hour {
		return i, a, errors.New("invitation TTL must be between 1s and 24h")
	}
	lock, err := os.Open(filepath.Join(root, "offline"))
	if err != nil {
		return i, a, err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return i, a, err
	}
	stage, err := os.MkdirTemp(filepath.Join(root, "offline"), ".issuer-*")
	if err != nil {
		return i, a, err
	}
	defer os.RemoveAll(stage)
	var origin Client
	if err = local.Read(filepath.Join(root, "client", "config.json"), &origin); err != nil {
		return i, a, err
	}
	var node Node
	if !identity.ValidName(origin.Default) {
		return i, a, errors.New("invalid original node")
	}
	if err = local.Read(filepath.Join(root, "nodes", origin.Default, "config.json"), &node); err != nil {
		return i, a, err
	}
	i = Invitation{ID: m.ID, Seeds: seeds, Key: make([]byte, 32), Expires: time.Now().Add(ttl).Unix()}
	rand.Read(i.Key)
	inviteDir := filepath.Join(stage, "invite")
	i.Auth, err = issueLeaf(root, inviteDir, "api", "join-"+ID(), "", ttl, false)
	if err != nil {
		return i, a, err
	}
	auth, err := identity.In(inviteDir).TLS()
	if err != nil {
		return i, a, err
	}
	b := bundle{Machine: m}
	b.API, err = issueLeaf(root, filepath.Join(stage, "api"), "api", "node-"+m.ID, m.Host, 365*24*time.Hour, false)
	if err != nil {
		return i, a, err
	}
	if m.Kind() != cluster.Worker {
		b.Token = node.Token
		b.Control, err = issueLeaf(root, filepath.Join(stage, "control"), "control", m.ID, m.Host, 365*24*time.Hour, m.Kind().Votes())
		if err != nil {
			return i, a, err
		}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return i, a, err
	}
	box, err := i.box()
	if err != nil {
		return i, a, err
	}
	a = Admission{Machine: m, Ticket: cluster.Enrollment{Fingerprint: Fingerprint(auth.Certificates[0].Leaf.Raw), Expires: i.Expires, Sealed: box.Seal(nil, nil, raw, []byte(m.ID))}}
	// Never overwrite an existing node, even one in a pre-upgrade deployment.
	archive := filepath.Join(root, "nodes", m.ID)
	if err = os.Mkdir(archive, 0700); err != nil {
		return i, a, fmt.Errorf("reserve node identity: %w", err)
	}
	if m.Kind() == cluster.Worker {
		if err := recordWorkerRole(root, m.ID); err != nil {
			return i, a, err
		}
	}
	for plane, leaf := range map[string]Leaf{"api": b.API, "control": b.Control} {
		if len(leaf.Cert) == 0 {
			continue
		}
		dir := filepath.Join(archive, plane)
		if err = os.Mkdir(dir, 0700); err != nil {
			return i, a, err
		}
		if err = identity.WriteNew(identity.In(dir).Cert, leaf.Cert); err != nil {
			return i, a, err
		}
	}
	return i, a, nil
}

func (i Invitation) Materialize(root string, w Welcome) error {
	box, err := i.box()
	if err != nil {
		return err
	}
	raw, err := box.Open(nil, nil, w.Sealed, []byte(i.ID))
	if err != nil {
		return errors.New("invalid sealed enrollment response")
	}
	var b bundle
	if err = json.Unmarshal(raw, &b); err != nil {
		return err
	}
	m := b.Machine
	if err = m.ValidateJoin(); err != nil || m.ID != i.ID || m.Participant().API != w.Endpoints[m.ID] {
		return errors.New("enrollment identity mismatch")
	}
	node := Node{Machine: m, Token: b.Token, Members: w.Members, Existing: true, Endpoints: w.Endpoints}
	dir := filepath.Join(root, "nodes", m.ID)
	if m.Kind() == cluster.Worker {
		delete(node.Endpoints, m.ID)
		node.Members = nil
		if len(node.Endpoints) == 0 || node.Token != "" || len(b.Control.Key) != 0 {
			return errors.New("invalid worker credentials")
		}
	} else if err = node.Cluster(dir).Validate(); err != nil {
		return err
	}
	if err = b.API.Install(filepath.Join(dir, "api")); err != nil {
		return err
	}
	if m.Kind() != cluster.Worker {
		if err = b.Control.Install(filepath.Join(dir, "control")); err != nil {
			return err
		}
	}
	if err = local.Write(filepath.Join(dir, "config.json"), node); err != nil {
		return err
	}
	return local.Write(filepath.Join(root, "local.json"), m.ID)
}

func (m Machine) CheckEndpoints(nodes map[string]cluster.Participant) error {
	for _, p := range nodes {
		if p.Phase == cluster.Removed {
			continue
		}
		for off := range 3 {
			url := "https://" + m.Address(off)
			if url == p.API || p.Compute != nil && (url == p.Compute.Client || url == p.Compute.Peer) {
				return fmt.Errorf("endpoint already reserved: %s", url)
			}
		}
	}
	return nil
}
