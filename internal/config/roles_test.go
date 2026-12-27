package config

import (
	"os"
	"testing"

	"gdac/internal/cluster"
	"gdac/internal/local"
)

func TestRoleTopologyAndLegacyDefaults(t *testing.T) {
	root := t.TempDir() + "/fleet"
	nodes := []Machine{
		{ID: "rented", Host: "127.0.0.1", Port: 9870, Role: cluster.Worker},
		{ID: "box", Host: "127.0.0.1", Port: 9880, Role: cluster.Voter},
		{ID: "entry", Host: "127.0.0.1", Port: 9890, EntryOnly: true},
		{ID: "desk", Host: "127.0.0.1", Port: 9900},
	}
	if err := Bootstrap(root, nodes); err != nil {
		t.Fatal(err)
	}
	var c Client
	if err := local.Read(root+"/client/config.json", &c); err != nil || c.Default == "rented" || len(c.Endpoints) != 2 || c.Endpoints["entry"] != "" || c.Endpoints["rented"] != "" {
		t.Fatal(c, err)
	}
	for _, m := range nodes {
		var cfg Node
		dir := root + "/nodes/" + m.ID
		if err := local.Read(dir+"/config.json", &cfg); err != nil {
			t.Fatal(err)
		}
		if !m.Kind().Votes() {
			if _, err := os.Stat(dir + "/control"); !os.IsNotExist(err) || cfg.Token != "" || len(cfg.Members) != 0 || cfg.Directory != nil {
				t.Fatal("non-voter received voter credentials")
			}
			continue
		}
		n := cfg.Network()
		if len(n.Voters()) != 2 || len(n.Gateways()) != 2 || len(n.Endpoints()) != 4 {
			t.Fatal(n)
		}
		for _, role := range nodes {
			p := n.Nodes[role.ID]
			if p.Kind() != role.Kind() || (p.Compute != nil) != role.Kind().Votes() {
				t.Fatal(p)
			}
		}
	}
	if err := RevokeNode(root, "rented"); err != nil {
		t.Fatal(err)
	}
	if err := RevokeNode(root, "box"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root + "/nodes/rented/control"); !os.IsNotExist(err) {
		t.Fatal("control files distributed to worker")
	}
	if err := os.Rename(root+"/offline/issued/desk/control.pem", root+"/lost"); err != nil {
		t.Fatal(err)
	}
	if err := RevokeNode(root, "desk"); err == nil {
		t.Fatal("missing voter credential treated as worker")
	}
	legacy := Node{Endpoints: map[string]string{"a": "aa", "b": "bb"}, Members: []cluster.Member{{ID: "a"}}}
	if legacy.Network().Nodes["a"].Kind() != cluster.Compute || legacy.Network().Nodes["b"].Kind() != cluster.Entry {
		t.Fatal("legacy roles changed")
	}
}

func TestRejectConflictingRoles(t *testing.T) {
	m := Machine{ID: "x", Host: "127.0.0.1", Port: 9870, Role: cluster.Worker}
	if Bootstrap(t.TempDir()+"/none", []Machine{m}) == nil {
		t.Fatal("worker formed a quorum")
	}
	m.EntryOnly = true
	if m.ValidateJoin() == nil {
		t.Fatal("ambiguous role")
	}
	m.EntryOnly = false
	m.Role = "typo"
	if m.ValidateJoin() == nil {
		t.Fatal("unknown role")
	}
	m.Role = cluster.Voter
	m.Virtual = true
	if m.ValidateJoin() == nil {
		t.Fatal("voter with virtual hardware")
	}
}
