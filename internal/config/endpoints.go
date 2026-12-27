package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/identity"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// The receiving device supplies only a Host, never a key, role, or ID to
// sign. Reserve public keys alongside the CLI leaf and encrypted receipt.
func endpointLeaf(root, stage, plane string, m Machine) (Leaf, error) {
	dir := filepath.Join(stage, plane)
	if m.Host != "" {
		name := m.ID
		if plane == "api" {
			name = "node-" + name
		}
		return issueLeaf(root, dir, plane, name, m.Host, 365*24*time.Hour, plane == "control")
	}
	issuer := filepath.Join(root, "offline", plane)
	ca, err := identity.LoadAuthority(issuer)
	if err != nil {
		return Leaf{}, err
	}
	files, err := ca.PrepareEndpoint(dir)
	if err != nil {
		return Leaf{}, err
	}
	var leaf Leaf
	for path, dest := range map[string]*[]byte{files.CA: &leaf.CA, files.Key: &leaf.Key, identity.In(issuer).CRL: &leaf.CRL} {
		*dest, err = os.ReadFile(path)
		if err != nil {
			return Leaf{}, err
		}
	}
	return leaf, nil
}

// BindEndpoints runs on the signing voter after the claim is committed.
// A later retry can complete a partial archive without rotating any keys.
func BindEndpoints(root string, m Machine) (cluster.EndpointCerts, error) {
	var result cluster.EndpointCerts
	if err := m.ValidateJoin(); err != nil {
		return result, err
	}
	dir := filepath.Join(root, "offline")
	lock, err := os.Open(dir)
	if err != nil {
		return result, err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return result, err
	}
	archive := filepath.Join(dir, "issued", m.ID)
	var role cluster.Role
	if local.Read(filepath.Join(archive, "role.json"), &role) != nil || role != m.Kind() {
		return result, errors.New("incorrect role in signing archive")
	}
	sign := func(plane, name string) ([]byte, error) {
		ca, err := identity.LoadAuthority(filepath.Join(dir, plane))
		if err != nil {
			return nil, err
		}
		return ca.BindEndpoint(filepath.Join(archive, plane+".pem"), name, m.Host, plane == "control")
	}
	result.API, err = sign("api", "node-"+m.ID)
	if err == nil && role.Votes() {
		result.Control, err = sign("control", m.ID)
	}
	return result, err
}

func (l Leaf) verifyEndpoint(name, host string) error {
	pair, err := tls.X509KeyPair(l.Cert, l.Key)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(l.CA) || !identity.ControlMatches(pair.Leaf, name) {
		return errors.New("invalid endpoint certificate or key")
	}
	_, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: host})
	return err
}
