package config

import (
	"os"
	"testing"
	"time"

	"gdac/internal/identity"
)

func TestSealedCredentialsAndRevocation(t *testing.T) {
	root := t.TempDir() + "/root"
	if err := Bootstrap(root, []Machine{{ID: "a", Host: "127.0.0.1", Port: 9870}}); err != nil {
		t.Fatal(err)
	}
	m := Machine{ID: "b", Host: "127.0.0.1", Port: 9880}
	i, a, err := IssueInvitation(root, "test", "a", InviteRequest{Machine: m, Lifetime: time.Minute}, Client{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root + "/offline/issued/b/key.pem"); !os.IsNotExist(err) {
		t.Fatal("issuer retained a node key")
	}
	n := Node{Endpoints: map[string]string{"a": "https://127.0.0.1:9870", "b": "https://127.0.0.1:9880"}}
	w := Welcome{Sealed: a.Ticket.Sealed, Endpoints: n.Endpoints, Members: append(n.Members, *m.Participant().Compute)}
	dst := t.TempDir()
	w.Sealed[0] ^= 1
	if i.Materialize(dst, w) == nil {
		t.Fatal("accepted modified enrollment response")
	}
	w.Sealed[0] ^= 1
	if err := i.Materialize(dst, w); err != nil {
		t.Fatal(err)
	}
	leaf, err := identity.In(dst + "/nodes/b/control").TLS()
	if err != nil || !identity.ControlMatches(leaf.Certificates[0].Leaf, "b") || identity.ControlMatches(leaf.Certificates[0].Leaf, "a") {
		t.Fatal("identity binding", err)
	}
	if err := RevokeNode(root, "b"); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationReceiptBinding(t *testing.T) {
	root := t.TempDir() + "/root"
	if err := Bootstrap(root, []Machine{{ID: "a", Host: "127.0.0.1", Port: 9870}}); err != nil {
		t.Fatal(err)
	}
	req := InviteRequest{Machine: Machine{ID: "b", Host: "127.0.0.1", Port: 9880}, Lifetime: time.Minute, RetryKey: make([]byte, 32)}
	issue := func(issuer string, r InviteRequest, exists bool) (string, error) {
		_, a, err := IssueInvitation(root, "test", issuer, r, Client{}, exists)
		return a.Ticket.Fingerprint, err
	}
	if _, err := issue("a", req, true); err == nil {
		t.Fatal("signed a new invitation for a reserved ID")
	}
	first, err := issue("a", req, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, existing := range []bool{false, true} {
		if retry, err := issue("a", req, existing); err != nil || retry != first {
			t.Fatal("retry did not preserve invitation before/after registration", err)
		}
		if _, err := issue("other", req, existing); err == nil {
			t.Fatal("different admin recovered a ticket")
		}
		other := req
		other.RetryKey = make([]byte, 32)
		other.RetryKey[0] = 1
		if _, err := issue("a", other, existing); err == nil {
			t.Fatal("different client recovered a ticket")
		}
		other = req
		other.Lifetime *= 2
		if _, err := issue("a", other, existing); err == nil {
			t.Fatal("changed ttl")
		}
	}
}
