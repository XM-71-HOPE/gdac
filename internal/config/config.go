// Package config bootstraps private, mutually authenticated clusters. Give
// each host only its own directory. The CA keys belong offline.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"gdac/internal/cluster"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/scheduler"
)

type Machine struct {
	ID                 string         `json:"id"`
	Host               string         `json:"host"`
	Port               int            `json:"port"`
	EntryOnly          bool           `json:"entry_only,omitempty"`
	Virtual            bool           `json:"virtual,omitempty"`
	Hardware           scheduler.Node `json:"hardware,omitempty"`
	AcceptAutoTransfer *bool          `json:"accept_auto_transfer,omitempty"`
	LinkRoots          []string       `json:"link_roots,omitempty"`
}

type Node struct {
	Machine
	Token     string            `json:"token"`
	Members   []cluster.Member  `json:"voters"`
	Endpoints map[string]string `json:"endpoints"`
}

type Client struct {
	Default   string            `json:"default"`
	Endpoints map[string]string `json:"endpoints"`
}

func ID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m Machine) Address(offset int) string {
	return net.JoinHostPort(m.Host, strconv.Itoa(m.Port+offset))
}

func Bootstrap(dir string, nodes []Machine) error {
	if len(nodes) == 0 {
		return errors.New("no nodes specified")
	}
	endpoints := map[string]string{}
	var voters []cluster.Member
	used := map[string]bool{}
	for _, m := range nodes {
		if !identity.ValidName(m.ID) || endpoints[m.ID] != "" || net.ParseIP(m.Host) == nil || m.Port < 1 || m.Port > 65533 {
			return fmt.Errorf("invalid node ID, IP address or base port: %q", m.ID)
		}
		if m.Virtual && (m.Hardware.RAM <= 0 || len(m.Hardware.GPUs) == 0 || m.EntryOnly) {
			return fmt.Errorf("invalid virtual hardware on %s", m.ID)
		}
		if m.Hardware.Allocations != nil {
			return errors.New("hardware cannot contain job allocations")
		}
		for off := range 3 {
			addr := m.Address(off)
			if used[addr] {
				return fmt.Errorf("overlapping endpoints at %s", addr)
			}
			used[addr] = true
		}
		endpoints[m.ID] = "https://" + m.Address(0)
		if !m.EntryOnly {
			voters = append(voters, cluster.Member{ID: m.ID, Client: "https://" + m.Address(1), Peer: "https://" + m.Address(2)})
		}
	}
	if len(voters) == 0 {
		return errors.New("at least one compute voter is required")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create new cluster directory: %w", err)
	}
	control, err := identity.NewAuthority("GDAC control")
	if err != nil {
		return err
	}
	api, err := identity.NewAuthority("GDAC API")
	if err != nil {
		return err
	}
	if err := control.Save(filepath.Join(dir, "offline", "control")); err != nil {
		return err
	}
	if err := api.Save(filepath.Join(dir, "offline", "api")); err != nil {
		return err
	}
	if _, err := api.Issue(filepath.Join(dir, "client"), "operator"); err != nil {
		return err
	}
	if err := local.Write(filepath.Join(dir, "client", "config.json"), Client{nodes[0].ID, endpoints}); err != nil {
		return err
	}
	token := ID()
	for _, m := range nodes {
		root := filepath.Join(dir, "nodes", m.ID)
		if _, err := control.Issue(filepath.Join(root, "control"), m.ID, m.Host); err != nil {
			return err
		}
		if _, err := api.Issue(filepath.Join(root, "api"), "node-"+m.ID, m.Host); err != nil {
			return err
		}
		if err := local.Write(filepath.Join(root, "config.json"), Node{m, token, voters, endpoints}); err != nil {
			return err
		}
	}
	return nil
}

func ParseMachines(data []byte) ([]Machine, error) {
	var machines []Machine
	err := json.Unmarshal(data, &machines)
	return machines, err
}

func (n Node) Cluster(dir string) cluster.Config {
	return cluster.Config{ID: n.ID, Token: n.Token, Dir: filepath.Join(dir, "etcd"), Control: identity.In(filepath.Join(dir, "control")), Members: n.Members}
}
