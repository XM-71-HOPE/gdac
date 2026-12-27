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
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
	NeedsHost bool   `json:"needs_host,omitempty"`
	ID        string `json:"id"`
	Expires   int64  `json:"expires"`
	Auth      Leaf   `json:"auth"`
	Seeds     Client `json:"seeds"`
	Key       []byte `json:"key"`
}
type InviteRequest struct {
	Machine    Machine       `json:"machine"`
	Lifetime   time.Duration `json:"lifetime"`
	TrustVoter bool          `json:"trust_voter"`
	RetryKey   []byte        `json:"retry_key,omitempty"`
}

type Admission struct {
	Machine Machine            `json:"machine"`
	Ticket  cluster.Enrollment `json:"ticket"`
}
type Claim struct {
	Host  string `json:"host,omitempty"`
	ID    string `json:"id"`
	Proof string `json:"proof"`
}
type Welcome struct {
	EndpointCerts cluster.EndpointCerts `json:"endpoint_certs,omitzero"`
	Sealed        []byte                `json:"sealed"`
	Members       []cluster.Member      `json:"members"`
	Endpoints     map[string]string     `json:"endpoints"`
}
type bundle struct {
	Machine              Machine
	Token                string
	API, Control, Client Leaf
}

func Fingerprint(raw []byte) string {
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}
func (m Machine) Participant() cluster.Participant {
	access := m.Access
	if access == "" {
		access = cluster.None
	}
	p := cluster.Participant{Access: access, Role: m.Kind(), Phase: cluster.Invited}
	if m.Host == "" {
		return p
	}
	p.API = "https://" + m.Address(0)
	if m.Kind().Votes() {
		p.Compute = &cluster.Member{ID: m.ID, Client: "https://" + m.Address(1), Peer: "https://" + m.Address(2)}
	}
	return p
}
func (m Machine) ValidateJoin() error {
	if m.Host == "" {
		return errors.New("missing --my-host for joining node")
	}
	return m.ValidateInvitation()
}

func (m Machine) ValidateInvitation() error {
	if (m.Access != "" && !m.Access.Valid()) || !identity.ValidName(m.ID) || len(m.ID) > 91 || m.Host != "" && !cluster.ValidHost(m.Host) || m.Port < 1 || m.Port > 65533 || len(m.LinkRoots) > 0 || !m.validRole() || !m.Kind().Executes() && m.Virtual || m.Hardware.Allocations != nil {
		return errors.New("invalid new node ID, host, role or port")
	}
	return nil
}

func (n Node) Network() cluster.Network {
	if n.Directory != nil {
		return cluster.Network{Nodes: n.Directory, RecoveryHash: n.RecoveryHash}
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
func invitationBox(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid invitation key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// A client keeps an independent random retry key until it has durably
// written the invitation. The portable signing archive only holds ciphertext.
// Bind retries to the same administrator, machine settings and original TTL.
type invitationReceipt struct {
	Invitation Invitation
	Ticket     cluster.Enrollment
}

func IssueInvitation(root, token, issuer string, req InviteRequest, seeds Client, existing bool) (Invitation, Admission, error) {
	m, ttl := req.Machine, req.Lifetime
	var i Invitation
	var a Admission
	if err := m.ValidateInvitation(); err != nil {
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
	var box cipher.AEAD
	var binding []byte
	if len(req.RetryKey) > 0 {
		box, err = invitationBox(req.RetryKey)
		if err != nil {
			return i, a, err
		}
		req.RetryKey = nil
		binding, err = json.Marshal(struct {
			Issuer  string
			Request InviteRequest
		}{issuer, req})
		if err != nil {
			return i, a, err
		}
	}
	archive := filepath.Join(root, "offline", "issued", m.ID)
	if _, err := os.Lstat(archive); existing || !os.IsNotExist(err) {
		if box == nil {
			return i, a, errors.New("node ID already reserved")
		}
		data, err := os.ReadFile(filepath.Join(archive, "receipt"))
		if err != nil {
			return i, a, errors.New("no recoverable invitation")
		}
		raw, err := box.Open(nil, nil, data, binding)
		var saved invitationReceipt
		if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Ticket.Expires <= time.Now().Unix() {
			return i, a, errors.New("invitation does not match or has expired")
		}
		return saved.Invitation, Admission{Machine: m, Ticket: saved.Ticket}, nil
	}
	stage, err := os.MkdirTemp(filepath.Join(root, "offline"), ".issuer-*")
	if err != nil {
		return i, a, err
	}
	defer os.RemoveAll(stage)
	if token == "" {
		return i, a, errors.New("missing issuer network token")
	}
	i = Invitation{NeedsHost: m.Host == "", ID: m.ID, Seeds: seeds, Key: make([]byte, 32), Expires: time.Now().Add(ttl).Unix()}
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
	b.API, err = endpointLeaf(root, stage, "api", m)
	if err != nil {
		return i, a, err
	}
	b.Client, err = issueLeaf(root, stage+"/client", "api", "cli-"+m.ID, "", 365*24*time.Hour, false)
	if err != nil {
		return i, a, err
	}
	if m.Kind().Votes() {
		b.Token = token
		b.Control, err = endpointLeaf(root, stage, "control", m)
		if err != nil {
			return i, a, err
		}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return i, a, err
	}
	seal, err := invitationBox(i.Key)
	if err != nil {
		return i, a, err
	}
	a = Admission{Machine: m, Ticket: cluster.Enrollment{Issuer: issuer, Fingerprint: Fingerprint(auth.Certificates[0].Leaf.Raw), Expires: i.Expires, Sealed: seal.Seal(nil, nil, raw, []byte(m.ID))}}
	if i.NeedsHost {
		a.Ticket.Port = m.Port
	}
	var receipt []byte
	if box != nil {
		payload, err := json.Marshal(invitationReceipt{i, a.Ticket})
		if err != nil {
			return i, a, err
		}
		receipt = box.Seal(nil, nil, payload, binding)
	}
	if err = archiveCertificates(root, stage, m, receipt); err != nil {
		return i, a, err
	}
	return i, a, nil
}

func (i Invitation) Materialize(root string, w Welcome) error {
	return i.InstallClaim(root, w, "")
}

func (i Invitation) InstallClaim(root string, w Welcome, host string) error {
	box, err := invitationBox(i.Key)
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
	if m.Host == "" {
		if !i.NeedsHost || !cluster.ValidHost(host) {
			return errors.New("missing or invalid claimed host")
		}
		m.Host = host
		b.API.Cert, b.Control.Cert = w.EndpointCerts.API, w.EndpointCerts.Control
		if err := b.API.verifyEndpoint("node-"+m.ID, host); err != nil {
			return err
		}
		if m.Kind().Votes() {
			if err := b.Control.verifyEndpoint(m.ID, host); err != nil {
				return err
			}
		} else if len(b.Control.Cert) != 0 {
			return errors.New("unexpected control certificate")
		}
	} else if i.NeedsHost || host != "" && host != m.Host {
		return errors.New("host conflicts with invitation")
	}
	if err = m.ValidateJoin(); err != nil || m.ID != i.ID || m.Participant().API != w.Endpoints[m.ID] {
		return errors.New("enrollment identity mismatch")
	}
	node := Node{Version: Version, Machine: m, Token: b.Token, Members: w.Members, Existing: true, Endpoints: w.Endpoints}
	dir := filepath.Join(root, "nodes", m.ID)
	node.Access = ""
	if !m.Kind().Votes() {
		delete(node.Endpoints, m.ID)
		if len(node.Endpoints) == 0 || node.Token != "" || len(b.Control.Key) != 0 || len(w.Members) != 0 {
			return errors.New("invalid non-voting credentials")
		}
	} else if err = node.Cluster(dir).Validate(); err != nil {
		return err
	}
	if err = installClient(filepath.Join(root, "client"), b.Client, node.Endpoints, m.ID); err != nil {
		return err
	}
	if err = b.API.Install(filepath.Join(dir, "api")); err != nil {
		return err
	}
	if m.Kind().Votes() {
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
	if m.Host == "" {
		return nil
	}
	for _, p := range nodes {
		if p.Phase == cluster.Removed || p.API == "" {
			continue
		}
		addresses := []string{p.API}
		if p.Compute != nil {
			addresses = append(addresses, p.Compute.Client, p.Compute.Peer)
		}
		for _, address := range addresses {
			u, err := url.Parse(address)
			if err != nil {
				return err
			}
			host := strings.ToLower(u.Hostname())
			if ip := net.ParseIP(host); ip != nil {
				host = ip.String()
			}
			for off := range 3 {
				if m.canonicalAddress(off) == net.JoinHostPort(host, u.Port()) {
					return fmt.Errorf("endpoint already reserved: %s", address)
				}
			}
		}
	}
	return nil
}
