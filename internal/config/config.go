// Package config bootstraps private, mutually authenticated clusters. Give
// each host only its own directory. Keep the authority private on the issuer.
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
	"strings"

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
	Access             cluster.Access `json:"access,omitempty"`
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
	// Local execution policy, intentionally excluded from Machine, enrollment
	// tickets, and remotely editable scheduling policy. Zero IDs use defaults.
	AllowUnsandboxed bool                           `json:"allow_unsandboxed,omitempty"`
	UnixFirst        uint32                         `json:"unix_first,omitempty"`
	UnixLast         uint32                         `json:"unix_last,omitempty"`
	UnixReadGID      uint32                         `json:"unix_read_gid,omitempty"`
	Version          int                            `json:"version"`
	RecoveryHash     string                         `json:"recovery_hash,omitempty"`
	Directory        map[string]cluster.Participant `json:"directory,omitempty"`
	Existing         bool                           `json:"existing,omitempty"`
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

func (m Machine) canonicalAddress(offset int) string {
	if ip := net.ParseIP(m.Host); ip != nil {
		m.Host = ip.String()
	}
	return strings.ToLower(m.Address(offset))
}

func Bootstrap(dir string, nodes []Machine) error {
	if len(nodes) == 0 {
		return errors.New("no nodes specified")
	}
	directory := cluster.Network{Nodes: map[string]cluster.Participant{}}
	var voters []cluster.Member
	used := map[string]bool{}
	for _, m := range nodes {
		if !m.validRole() || (m.Access != "" && !m.Access.Valid()) {
			return fmt.Errorf("invalid node role on %q", m.ID)
		}
		if !identity.ValidName(m.ID) || len(m.ID) > 91 || directory.Nodes[m.ID].API != "" || !cluster.ValidHost(m.Host) || m.Port < 1 || m.Port > 65533 {
			return fmt.Errorf("invalid node ID, host or base port: %q", m.ID)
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
			addr := m.canonicalAddress(off)
			if used[addr] {
				return fmt.Errorf("overlapping endpoints at %s", addr)
			}
			used[addr] = true
		}
		p := m.Participant()
		p.Phase = cluster.Active
		directory.Nodes[m.ID] = p
		if m.Kind().Votes() {
			if len(voters) == 0 && m.Access != "" && m.Access != cluster.Admin {
				return errors.New("the first bootstrap voter must have admin access")
			}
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
	primary := voters[0].ID
	admin := directory.Nodes[primary]
	admin.Access = cluster.Admin
	directory.Nodes[primary] = admin
	endpoints := directory.Gateways()
	code, err := NewRecovery(filepath.Join(dir, "recovery.code"))
	if err != nil {
		return err
	}
	token := ID()
	for _, m := range nodes {
		root := filepath.Join(dir, "nodes", m.ID)
		node := Node{Version: Version, Machine: m, Endpoints: endpoints}
		node.Access = "" // The live membership record owns all grants.
		if err := issueClient(api, dir, root, m.ID, primary, endpoints); err != nil {
			return err
		}
		if m.Kind().Votes() {
			node.RecoveryHash = Fingerprint([]byte(code))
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
		if err := archiveCertificates(dir, root, m, nil); err != nil {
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

// Keep every public leaf with the signing authority so it can move to
// another voter without taking any device private keys or execution state.
func archiveCertificates(root, source string, m Machine, receipt []byte) error {
	dir := filepath.Join(root, "offline", "issued")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// A crash while saving individual leaves must not reserve a partial ID.
	archive, err := os.MkdirTemp(dir, ".issuing-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(archive)
	planes := []string{"api", "client"}
	if m.Kind().Votes() {
		planes = append(planes, "control")
	}
	for _, plane := range planes {
		src, dst := identity.In(filepath.Join(source, plane)).Cert, filepath.Join(archive, plane+".pem")
		if m.Host == "" && plane != "client" {
			src += ".pub"
			dst += ".pub"
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err = identity.WriteNew(dst, data); err != nil {
			return err
		}
	}
	if err := local.Write(filepath.Join(archive, "role.json"), m.Kind()); err != nil {
		return err
	}
	if len(receipt) != 0 {
		if err := identity.WriteNew(filepath.Join(archive, "receipt"), receipt); err != nil {
			return err
		}
	}
	if err := local.SyncDir(archive); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, archive, unix.AT_FDCWD, filepath.Join(dir, m.ID), unix.RENAME_NOREPLACE); err != nil {
		return fmt.Errorf("reserve node identity: %w", err)
	}
	return local.SyncDir(dir)
}

// RevokeNode updates the portable authority and any co-located device
// directories. Administrators distribute both lists to the other hosts.
func RevokeNode(dir, id string) error {
	if !identity.ValidName(id) {
		return errors.New("invalid node ID")
	}
	authority := filepath.Join(dir, "offline")
	lock, err := os.Open(authority)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	archive := filepath.Join(authority, "issued", id)
	var role cluster.Role
	if err := local.Read(filepath.Join(archive, "role.json"), &role); err != nil || role == "" || !(Machine{Role: role}).validRole() {
		return errors.New("unknown node or incomplete issuer archive")
	}
	nodes, err := os.ReadDir(filepath.Join(dir, "nodes"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, plane := range []string{"control", "api"} {
		if plane == "control" && !role.Votes() {
			continue
		}
		ca := identity.In(filepath.Join(authority, plane))
		name := id
		if plane == "api" {
			name = "node-" + id
		}
		b, err := identity.Revoke(ca, identity.Files{Cert: filepath.Join(archive, plane+".pem")}, name)
		if err != nil {
			return err
		}
		if plane == "api" {
			b, err = identity.Revoke(ca, identity.Files{Cert: filepath.Join(archive, "client.pem")}, "cli-"+id)
			if err != nil {
				return err
			}
		}
		// Do not create credential directories on nodes without that plane.
		paths := []string{}
		if plane == "api" {
			paths = append(paths, filepath.Join(dir, "client"))
		}
		for _, n := range nodes {
			if !n.IsDir() || !identity.ValidName(n.Name()) {
				continue
			}
			root := filepath.Join(dir, "nodes", n.Name())
			paths = append(paths, filepath.Join(root, plane))
			if plane == "api" {
				paths = append(paths, filepath.Join(root, "client"))
			}
		}
		for _, path := range paths {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			if err := local.WriteBytes(identity.In(path).CRL, b); err != nil {
				return err
			}
		}
	}
	return nil
}
