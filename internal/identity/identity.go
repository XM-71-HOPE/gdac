// Package identity issues TLS identities for a private GDAC deployment.
// The control plane and the user API have separate roots of trust.
package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"gdac/internal/local"
)

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,95}$`)

func ValidName(s string) bool { return validName.MatchString(s) }

type Files struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
	CRL  string `json:"crl,omitempty"`
}

func In(dir string) Files {
	return Files{CA: filepath.Join(dir, "ca.pem"), Cert: filepath.Join(dir, "cert.pem"), Key: filepath.Join(dir, "key.pem"), CRL: filepath.Join(dir, "revoked.der")}
}

type Authority struct {
	cert *x509.Certificate
	key  ed25519.PrivateKey
}

func template(name string, lifetime time.Duration) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(lifetime),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
	}, nil
}

func NewAuthority(name string) (*Authority, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	t, err := template(name, 10*365*24*time.Hour)
	if err != nil {
		return nil, err
	}
	t.IsCA = true
	t.MaxPathLenZero = true
	t.KeyUsage |= x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	data, err := x509.CreateCertificate(rand.Reader, t, t, pub, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(data)
	if err != nil {
		return nil, err
	}
	return &Authority{cert, key}, nil
}

// WriteNew refuses to overwrite certificates, private keys or node config.
func WriteNew(path string, p []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(p)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func block(kind string, b []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b})
}

func save(dir string, files Files, root, cert []byte, key ed25519.PrivateKey) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := WriteNew(files.CA, block("CERTIFICATE", root)); err != nil {
		return err
	}
	if cert != nil {
		if err := WriteNew(files.Cert, block("CERTIFICATE", cert)); err != nil {
			return err
		}
	}
	return WriteNew(files.Key, block("PRIVATE KEY", der))
}

func (a *Authority) Save(dir string) error {
	if err := save(dir, In(dir), a.cert.Raw, nil, a.key); err != nil {
		return err
	}
	return a.initialList(In(dir))
}

func (a *Authority) Issue(dir, name string, hosts ...string) (Files, error) {
	return a.IssueFor(dir, name, 365*24*time.Hour, false, hosts...)
}

// The role CN contains a space and cannot collide with any static node ID.
// The CA binds each dynamic voter's own ID in its organizational unit.
const ComputeCN = "GDAC compute"

func ControlMatches(cert *x509.Certificate, id string) bool {
	s := cert.Subject
	return s.CommonName == id || s.CommonName == ComputeCN && len(s.OrganizationalUnit) == 1 && s.OrganizationalUnit[0] == id
}

func LoadAuthority(dir string) (*Authority, error) {
	files := In(dir)
	pair, err := tls.LoadX509KeyPair(files.CA, files.Key)
	if err != nil {
		return nil, err
	}
	key, ok := pair.PrivateKey.(ed25519.PrivateKey)
	if !ok || !pair.Leaf.IsCA {
		return nil, errors.New("invalid deployment authority")
	}
	return &Authority{cert: pair.Leaf, key: key}, nil
}

func (a *Authority) IssueFor(dir, name string, lifetime time.Duration, voter bool, hosts ...string) (Files, error) {
	files := In(dir)
	if !ValidName(name) {
		return files, errors.New("invalid certificate name")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return files, err
	}
	der, err := a.signLeaf(pub, name, lifetime, voter, hosts...)
	if err != nil {
		return files, err
	}
	if err := save(dir, files, a.cert.Raw, der, key); err != nil {
		return files, err
	}
	return files, a.initialList(files)
}

func (a *Authority) signLeaf(pub ed25519.PublicKey, name string, lifetime time.Duration, voter bool, hosts ...string) ([]byte, error) {
	t, err := template(name, lifetime)
	if err != nil {
		return nil, err
	}
	if voter {
		t.Subject.CommonName = ComputeCN
		t.Subject.OrganizationalUnit = []string{name}
	}
	t.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	if len(hosts) > 0 {
		t.ExtKeyUsage = append(t.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			t.IPAddresses = append(t.IPAddresses, ip)
		} else {
			t.DNSNames = append(t.DNSNames, host)
		}
	}
	return x509.CreateCertificate(rand.Reader, t, a.cert, pub, a.key)
}

// PrepareEndpoint creates only the key pair. Keep the private half inside
// the sealed invitation response and archive only the public half.
func (a *Authority) PrepareEndpoint(dir string) (Files, error) {
	f := In(dir)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return f, err
	}
	if err := save(dir, f, a.cert.Raw, nil, key); err != nil {
		return f, err
	}
	return f, WriteNew(f.Cert+".pub", pub)
}

// BindEndpoint signs the archived public key only after a majority has
// bound the Host. Reuse a previously archived leaf on a lost response.
func (a *Authority) BindEndpoint(path, name, host string, voter bool) ([]byte, error) {
	pub, err := os.ReadFile(path + ".pub")
	if err != nil || len(pub) != ed25519.PublicKeySize || !ValidName(name) || host == "" {
		return nil, errors.New("missing or invalid pending endpoint")
	}
	if _, err := os.Stat(path); err == nil {
		leaf, err := certificate(path)
		if err != nil || !ControlMatches(leaf, name) || leaf.CheckSignatureFrom(a.cert) != nil || leaf.VerifyHostname(host) != nil || !ed25519.PublicKey(pub).Equal(leaf.PublicKey) {
			return nil, errors.New("existing endpoint certificate mismatch")
		}
		return block("CERTIFICATE", leaf.Raw), nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	der, err := a.signLeaf(pub, name, 365*24*time.Hour, voter, host)
	if err != nil {
		return nil, err
	}
	data := block("CERTIFICATE", der)
	return data, local.WriteBytes(path, data)
}

// TLS returns a mutually authenticated config. The caller must additionally
// authorize the verified peer for each operation.
func (f Files) TLS() (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(f.Cert, f.Key)
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(f.CA)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("cannot parse CA certificate")
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: roots, ClientCAs: roots,
		ClientAuth: tls.RequireAndVerifyClientCert, Certificates: []tls.Certificate{cert},
	}
	if f.CRL != "" {
		cfg.VerifyConnection = func(c tls.ConnectionState) error {
			data, err := os.ReadFile(f.CRL)
			if err != nil {
				return err
			}
			crl, err := x509.ParseRevocationList(data)
			if err != nil {
				return err
			}
			if len(c.VerifiedChains) == 0 || len(c.VerifiedChains[0]) < 2 ||
				crl.CheckSignatureFrom(c.VerifiedChains[0][1]) != nil || time.Now().After(crl.NextUpdate) || time.Now().Before(crl.ThisUpdate) {
				return errors.New("invalid or expired revocation list")
			}
			for _, r := range crl.RevokedCertificateEntries {
				if r.SerialNumber.Cmp(c.PeerCertificates[0].SerialNumber) == 0 {
					return fmt.Errorf("revoked certificate for %q", c.PeerCertificates[0].Subject.CommonName)
				}
			}
			return nil
		}
	}
	return cfg, nil
}
