package config

import (
	"errors"
	"os"
	"path/filepath"

	"gdac/internal/identity"
	"gdac/internal/local"
)

func Root() string {
	if p := os.Getenv("GDAC_ROOT"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gdac")
}
func ClientDir() string {
	if p := os.Getenv("GDAC_HOME"); p != "" {
		return p
	}
	if root := Root(); root != "" {
		return filepath.Join(root, "client")
	}
	return ""
}

func NodeDir() (string, error) {
	if dir := os.Getenv("GDAC_NODE_DIR"); dir != "" {
		return dir, nil
	}
	root := Root()
	var id string
	if root == "" || local.Read(filepath.Join(root, "local.json"), &id) != nil || !identity.ValidName(id) {
		return "", errors.New("select a local node directory with --dir or initialize a single node first")
	}
	return filepath.Join(root, "nodes", id), nil
}
