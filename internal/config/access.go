package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"gdac/internal/cluster"
	"gdac/internal/identity"
	"gdac/internal/local"
)

// Version 2 excludes all legacy operator and entry control credentials.
const Version = 2

type ChangeAccess struct {
	Node   string         `json:"node"`
	Access cluster.Access `json:"access"`
}

type Recovery struct {
	Code     string `json:"code"`
	NextHash string `json:"next_hash"`
}

func NewRecovery(path string) (string, error) {
	var b [32]byte
	rand.Read(b[:])
	code := hex.EncodeToString(b[:])
	if err := identity.WriteNew(path, []byte(code+"\n")); err != nil {
		return "", err
	}
	return code, local.SyncDir(filepath.Dir(path))
}

func installClient(dir string, leaf Leaf, endpoints map[string]string, id string) error {
	if len(endpoints) == 0 {
		return errors.New("no voting endpoint")
	}
	if err := leaf.Install(dir); err != nil {
		return err
	}
	cfg, err := identity.In(dir).TLS()
	if err != nil || cfg.Certificates[0].Leaf.Subject.CommonName != "cli-"+id {
		return errors.New("incorrect client identity")
	}
	target := id
	if endpoints[id] == "" {
		target = slices.Sorted(maps.Keys(endpoints))[0]
	}
	return local.Write(filepath.Join(dir, "config.json"), Client{target, endpoints})
}

// Keep the primary client at the conventional path. Every other static
// deployment ships its device-specific client inside that device's package.
func issueClient(api *identity.Authority, deployment, root, id, primary string, endpoints map[string]string) error {
	dir := filepath.Join(root, "client")
	files, err := api.Issue(dir, "cli-"+id)
	if err != nil {
		return err
	}
	if id == primary {
		var leaf Leaf
		for name, dest := range map[string]*[]byte{files.Cert: &leaf.Cert, files.CA: &leaf.CA, files.CRL: &leaf.CRL, files.Key: &leaf.Key} {
			*dest, err = os.ReadFile(name)
			if err != nil {
				return err
			}
		}
		if err = installClient(filepath.Join(deployment, "client"), leaf, endpoints, id); err != nil {
			return err
		}
	}
	target := primary
	if endpoints[id] != "" {
		target = id
	}
	return local.Write(filepath.Join(dir, "config.json"), Client{target, endpoints})
}
