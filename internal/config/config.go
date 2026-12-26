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
	"golang.org/x/sys/unix"
)

func (m Machine) Kind() cluster.Role {
	if m.Role != "" {
		return m.Role
	}
	if m.EntryOnly {
		return cluster.Entry
	}
	return cluster.Compute
}

func (m Machine) validRole() bool {
	r := m.Kind()
	return (!m.EntryOnly || m.Role == "") && (r == cluster.Entry || r == cluster.Worker || r == cluster.Voter || r == cluster.Compute)
}

type Machine struct {
	Role               cluster.Role   `json:"role,omitempty"`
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
	Directory map[string]cluster.Participant `json:"directory,omitempty"`
	Existing  bool                           `json:"existing,omitempty"`
	Machine
	Token     string            `json:"token,omitempty"`
	Members   []cluster.Member  `json:"voters,omitempty"`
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
	directory := cluster.Network{Nodes: map[string]cluster.Participant{}}
	var voters []cluster.Member
	used := map[string]bool{}
	for _, m := range nodes {
		if !m.validRole() {
			return fmt.Errorf("invalid node role on %q", m.ID)
		}
		if !identity.ValidName(m.ID) || len(m.ID) > 91 || directory.Nodes[m.ID].API != "" || net.ParseIP(m.Host) == nil || m.Port < 1 || m.Port > 65533 {
			return fmt.Errorf("invalid node ID, IP address or base port: %q", m.ID)
		}
		if m.Virtual && (m.Hardware.RAM <= 0 || len(m.Hardware.GPUs) == 0 || !m.Kind().Executes()) {
			return fmt.Errorf("invalid virtual hardware on %s", m.ID)
		}
		if m.Virtual {
			test := m.Hardware
			test.ID = m.ID
			if _, err := scheduler.Schedule(scheduler.Snapshot{Nodes: []scheduler.Node{test}}); err != nil {
				return fmt.Errorf("virtual node %s: %w", m.ID, err)
			}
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
		p := m.Participant()
		p.Phase = cluster.Active
		directory.Nodes[m.ID] = p
		if m.Kind().Votes() {
			voters = append(voters, *p.Compute)
		}
	}
	if len(voters) == 0 {
		return errors.New("at least one voter is required")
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
	endpoints := directory.Gateways()
	primary := nodes[0].ID
	if endpoints[primary] == "" {
		primary = voters[0].ID
	}
	if err := local.Write(filepath.Join(dir, "client", "config.json"), Client{primary, endpoints}); err != nil {
		return err
	}
	token := ID()
	for _, m := range nodes {
		root := filepath.Join(dir, "nodes", m.ID)
		node := Node{Machine: m, Endpoints: endpoints}
		if m.Kind() == cluster.Worker {
			if err := recordWorkerRole(dir, m.ID); err != nil {
				return err
			}
		} else {
			node.Directory = directory.Nodes
			node.Token = token
			node.Members = voters
			if _, err := control.Issue(filepath.Join(root, "control"), m.ID, m.Host); err != nil {
				return err
			}
		}
		if _, err := api.Issue(filepath.Join(root, "api"), "node-"+m.ID, m.Host); err != nil {
			return err
		}
		if err := local.Write(filepath.Join(root, "config.json"), node); err != nil {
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
	return cluster.Config{Existing: n.Existing, ID: n.ID, Token: n.Token, Dir: filepath.Join(dir, "etcd"), Control: identity.In(filepath.Join(dir, "control")), Members: n.Members}
}

// Keep this marker in the issuer's offline archive. A missing control
// certificate alone is not evidence that the node never received one.
func recordWorkerRole(root, id string) error {
	return local.Write(filepath.Join(root, "offline", id+".role"), cluster.Worker)
}

// RevokeNode updates the offline deployment tree. It never changes the
// voter denominator. Operators distribute the two signed lists to live hosts.
func RevokeNode(dir, id string) error {
	if !identity.ValidName(id) {
		return errors.New("invalid node ID")
	}
	lock, err := os.Open(filepath.Join(dir, "offline"))
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	nodes, err := os.ReadDir(filepath.Join(dir, "nodes"))
	if err != nil {
		return err
	}
	known := make(map[string]cluster.Role)
	for _, n := range nodes {
		if !n.IsDir() {
			continue
		}
		if !identity.ValidName(n.Name()) {
			return errors.New("invalid deployment node")
		}
		var role cluster.Role
		err := local.Read(filepath.Join(dir, "offline", n.Name()+".role"), &role)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		known[n.Name()] = role
	}
	if _, ok := known[id]; !ok {
		return errors.New("unknown node")
	}
	for _, plane := range []string{"control", "api"} {
		if plane == "control" && known[id] == cluster.Worker {
			continue
		}
		name := id
		if plane == "api" {
			name = "node-" + id
		}
		b, err := identity.Revoke(identity.In(filepath.Join(dir, "offline", plane)), identity.In(filepath.Join(dir, "nodes", id, plane)), name)
		if err != nil {
			return err
		}
		for node := range known {
			if plane == "control" && known[node] == cluster.Worker {
				continue
			}
			if err := local.WriteBytes(identity.In(filepath.Join(dir, "nodes", node, plane)).CRL, b); err != nil {
				return err
			}
		}
		if plane == "api" {
			if err := local.WriteBytes(identity.In(filepath.Join(dir, "client")).CRL, b); err != nil {
				return err
			}
		}
	}
	return nil
}
