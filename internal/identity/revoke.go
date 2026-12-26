package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"time"

	"gdac/internal/local"
)

// RequirePeer adds endpoint authorization without replacing revocation checks.
func RequirePeer(cfg *tls.Config, name string) {
	verify := cfg.VerifyConnection
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		if verify != nil {
			if err := verify(state); err != nil {
				return err
			}
		}
		if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 || state.PeerCertificates[0].Subject.CommonName != name {
			return fmt.Errorf("expected peer %q", name)
		}
		return nil
	}
}

func (a *Authority) list(number *big.Int, entries []x509.RevocationListEntry) ([]byte, error) {
	return x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number: number, ThisUpdate: time.Now().Add(-5 * time.Minute), NextUpdate: a.cert.NotAfter,
		RevokedCertificateEntries: entries,
	}, a.cert, a.key)
}
func (a *Authority) initialList(f Files) error {
	data, err := a.list(big.NewInt(1), nil)
	if err != nil {
		return err
	}
	return WriteNew(f.CRL, data)
}

func certificate(path string) (*x509.Certificate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, _ := pem.Decode(b)
	if p == nil {
		return nil, errors.New("expected a PEM certificate")
	}
	return x509.ParseCertificate(p.Bytes)
}

// Revoke is called with the deployment lock held. The signed offline list
// is authoritative. Repeating a partially distributed update is safe.
func Revoke(offline Files, leaf Files, name string) ([]byte, error) {
	root, err := certificate(offline.CA)
	if err != nil {
		return nil, err
	}
	cert, err := certificate(leaf.Cert)
	if err != nil {
		return nil, err
	}
	if cert.IsCA || cert.Subject.CommonName != name || cert.CheckSignatureFrom(root) != nil {
		return nil, errors.New("incorrect revocation target")
	}
	data, err := os.ReadFile(offline.CRL)
	if err != nil {
		return nil, err
	}
	old, err := x509.ParseRevocationList(data)
	if err != nil || old.Number == nil || old.CheckSignatureFrom(root) != nil {
		return nil, errors.New("invalid offline revocation list")
	}
	for _, entry := range old.RevokedCertificateEntries {
		if entry.SerialNumber.Cmp(cert.SerialNumber) == 0 {
			return data, nil
		}
	}
	pair, err := tls.LoadX509KeyPair(offline.CA, offline.Key)
	if err != nil {
		return nil, err
	}
	key, ok := pair.PrivateKey.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("unsupported issuer key")
	}
	ca := Authority{root, key}
	data, err = ca.list(new(big.Int).Add(old.Number, big.NewInt(1)), append(old.RevokedCertificateEntries, x509.RevocationListEntry{SerialNumber: cert.SerialNumber, RevocationTime: time.Now()}))
	if err != nil {
		return nil, err
	}
	return data, local.WriteBytes(offline.CRL, data)
}
