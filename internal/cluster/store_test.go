package cluster

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"gdac/internal/identity"
)

func deployment(t *testing.T) []Config {
	t.Helper()
	ca, err := identity.NewAuthority("gdac test")
	if err != nil {
		t.Fatal(err)
	}
	var listeners []net.Listener
	defer func() {
		for _, l := range listeners {
			l.Close()
		}
	}()
	addr := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, l)
		return "https://" + l.Addr().String()
	}
	var members []Member
	for _, id := range []string{"a", "b", "c"} {
		members = append(members, Member{id, addr(), addr()})
	}
	var configs []Config
	for _, id := range []string{"a", "b", "c", "entry"} {
		dir := t.TempDir()
		files, err := ca.Issue(filepath.Join(dir, "tls"), id, "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		configs = append(configs, Config{ID: id, Dir: filepath.Join(dir, "etcd"), Token: "test", Control: files, Members: members})
	}
	return configs
}

func TestQuorumAndRecoveryT10T16T65(t *testing.T) {
	if testing.Short() {
		t.Skip("starts three independent etcd members")
	}
	configs := deployment(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	stores := map[int]*Store{}
	defer func() {
		for _, s := range stores {
			s.Close()
		}
	}()
	open := func(i int) {
		s, err := Open(configs[i])
		if err != nil {
			t.Fatal(err)
		}
		stores[i] = s
	}
	for i := range configs[:3] {
		open(i)
	}
	read := func(i int) View {
		v, err := stores[i].Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	register := func(i int) *Session {
		s, err := stores[i].Register(ctx, 3, []byte("ready"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := register(0), register(1)
	if db, err := Open(configs[3]); err == nil {
		db.Close()
		t.Fatal("non-voter opened the control store")
	}
	if won, err := a.Campaign(ctx); err != nil || !won {
		t.Fatalf("election: %v %v", won, err)
	}
	if won, err := b.Campaign(ctx); err != nil || won {
		t.Fatalf("double leader: %v %v", won, err)
	}
	v := read(1)
	// A registration that arrives before the forget transaction wins, even
	// when the network and job revisions have not changed since the check.
	if err := a.Forget(ctx, v, "b", []byte("abandon")); !errors.Is(err, ErrConflict) {
		t.Fatalf("forgot a registered node: %v", err)
	}
	if err := b.Publish(ctx, []byte("changed")); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(ctx, v, []byte("stale")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale node sample: %v", err)
	}
	if err := b.RecordNodeEdit(ctx, v, []byte("stale settings"), "b"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale node edit: %v", err)
	}
	v = read(0)
	if err := b.Heartbeat(ctx, v); err != nil {
		t.Fatal(err)
	}
	if seen := read(0); !seen.Confirmed("b", time.Now().UnixMilli()) || v.Active["b"].revision != seen.Active["b"].revision {
		t.Fatal("heartbeat failed to confirm b independently of the scheduling snapshot")
	}
	if err := a.Commit(ctx, v, []byte("grant-1")); err != nil {
		t.Fatal(err)
	}
	if err := b.Record(ctx, v, []byte("stale")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write: %v", err)
	}
	old := read(0)
	if err := b.Commit(ctx, old, []byte("grant-2")); !errors.Is(err, ErrNotLeader) {
		t.Fatalf("follower grant: %v", err)
	}

	// Crash without resigning or revoking the leader's session. The committed
	// grant survives even though the original caller did not record a reply.
	t.Log("losing the leader after a committed grant")
	stores[0].Close()
	delete(stores, 0)
	for {
		won, err := b.Campaign(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if won {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	next := read(1)
	if next.Leader != "b" || next.Term <= old.Term || string(next.State) != "grant-1" || next.Revision != old.Revision {
		t.Fatalf("after takeover: %+v", next)
	}

	open(0)
	again := register(0)
	if err := again.Commit(ctx, old, []byte("grant-2")); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale term accepted: %v", err)
	}
	if string(read(0).State) != "grant-1" {
		t.Fatal("lost first grant")
	}
	if err := b.Commit(ctx, read(1), []byte("reconciled")); err != nil {
		t.Fatal(err)
	}

	t.Log("removing two of three voters")
	next = read(1)
	stores[0].Close()
	delete(stores, 0)
	stores[2].Close()
	delete(stores, 2)
	limited, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if err := b.Commit(limited, next, []byte("minority")); err == nil {
		t.Fatal("minority approved a decision")
	}
	if _, err := stores[1].Read(limited); err == nil {
		t.Fatal("minority served a linearizable read")
	}
}

func TestTwoVotersT19T65(t *testing.T) {
	if testing.Short() {
		t.Skip("requires loopback")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	cfg := deployment(t)
	open := func(i int) *Store {
		c := cfg[i]
		c.Members = c.Members[:2]
		store, err := Open(c)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	a := open(0)
	defer a.Close()
	b := open(1)
	session, err := a.Register(ctx, 3, []byte("compute"))
	if err != nil {
		t.Fatal(err)
	}
	if won, err := session.Campaign(ctx); err != nil || !won {
		t.Fatal(won, err)
	}
	view, err := a.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Commit(ctx, view, []byte("both voters")); err != nil {
		t.Fatal(err)
	}
	view, err = a.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// An authorization checked against this view expires with its revision.
	view.Network.Nodes = map[string]Participant{"a": {Phase: Active, Access: Viewer}}
	if err := session.UpdateNetwork(ctx, view); err != nil {
		t.Fatal(err)
	}
	if err := session.Record(ctx, view, []byte("stale grant")); !errors.Is(err, ErrConflict) {
		t.Fatalf("write after access change: %v", err)
	}
	view, err = a.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	short, stop := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer stop()
	if err := session.Commit(short, view, []byte("only one voter")); err == nil {
		t.Fatal("dispatch without a compute majority")
	}
}
