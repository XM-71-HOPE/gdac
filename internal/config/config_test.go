package config

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"testing"

	"gdac/internal/identity"
)

func TestRevocationListsT13(t *testing.T) {
	root := t.TempDir() + "/deployment"
	nodes := []Machine{{ID: "a", Host: "127.0.0.1", Port: 9870}, {ID: "b", Host: "127.0.0.1", Port: 9880}, {ID: "c", Host: "127.0.0.1", Port: 9890}}
	if err := Bootstrap(root, nodes); err != nil {
		t.Fatal(err)
	}
	if err := RevokeNode(root, "../a"); err == nil {
		t.Fatal("invalid ID accepted")
	}
	for _, id := range []string{"a", "b", "a"} {
		if err := RevokeNode(root, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, plane := range []string{"api", "control", "client"} {
		for _, node := range nodes {
			f := identity.In(root + "/nodes/c/" + plane)
			cfg, err := f.TLS()
			if err != nil {
				t.Fatal(err)
			}
			peer, err := identity.In(root + "/nodes/" + node.ID + "/" + plane).TLS()
			if err != nil {
				t.Fatal(err)
			}
			leaf := peer.Certificates[0].Leaf
			cert, err := os.ReadFile(f.CA)
			if err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AppendCertsFromPEM(cert)
			opts := x509.VerifyOptions{Roots: roots}
			if plane == "client" {
				if _, err := leaf.Verify(opts); err == nil {
					t.Fatal("client can act as a server")
				}
				opts.KeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			}
			chains, err := leaf.Verify(opts)
			if err != nil {
				t.Fatal(err)
			}
			state := tls.ConnectionState{VerifiedChains: chains, PeerCertificates: []*x509.Certificate{leaf}}
			identity.RequirePeer(cfg, leaf.Subject.CommonName)
			if err := cfg.VerifyConnection(state); (err == nil) != (node.ID == "c") {
				t.Fatalf("%s %s: %v", plane, node.ID, err)
			}
			identity.RequirePeer(cfg, "wrong")
			if cfg.VerifyConnection(state) == nil {
				t.Fatal("wrong peer accepted")
			}
		}
	}
}
