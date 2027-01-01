package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNativePolicyRequiresExplicitOptIn(t *testing.T) {
	node := t.TempDir()
	b := Backend{Node: "w", Root: filepath.Join(node, "work")}
	if err := os.WriteFile(filepath.Join(node, "runtime-unix.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	b.ConfigureNative(false)
	if b.native {
		t.Fatal("lab policy enabled dispatch")
	}
	for _, o := range []NativeOptions{
		{UIDRange: "45101-45102"}, {ReadGID: "45120"}, {AllowUnix: true}, {AllowUnix: true, UIDRange: "1-65533", ReadGID: "12220"}, {AllowUnix: true, UIDRange: "45101-45102", ReadGID: "45102"}, {AllowUnix: true, UIDRange: "45101", ReadGID: "45120"}, {AllowUnix: true, UIDRange: "45102-45101", ReadGID: "45120"}, {AllowUnix: true, UIDRange: "45101-45102", ReadGID: "0"},
	} {
		if _, err := o.requestedPool(); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	pool, err := (NativeOptions{AllowUnix: true, UIDRange: "45101-45102", ReadGID: "45120"}).requestedPool()
	if err != nil || pool != (uidPool{First: 45101, Last: 45102, Read: 45120}) {
		t.Fatal(pool, err)
	}
	policy := nativePolicy{Version: 1, AllowUnix: true, Node: "w", Pool: pool, IPC: ipcSockets}
	if err := saveNativePolicy(b.policyPath(), policy); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(b.policyPath())
	if err != nil {
		t.Fatal(err)
	}
	policy.IPC = ipcShm
	if err := saveNativePolicy(b.policyPath(), policy); !errors.Is(err, os.ErrExist) {
		t.Fatal("policy replaced", err)
	}
	after, err := os.ReadFile(b.policyPath())
	if err != nil || string(before) != string(after) {
		t.Fatal(err)
	}
	if err := os.Chmod(b.policyPath(), 0644); err != nil {
		t.Fatal(err)
	}
	b.localGPU = true
	b.ConfigureNative(false)
	if b.localGPU || !b.native {
		t.Fatal("unexpected laboratory selection")
	}
	if _, err := b.pool(); err == nil {
		t.Fatal("accepted unsafe policy")
	}
}
func TestReservedUnixIdentities(t *testing.T) {
	p := uidPool{First: 45101, Last: 45102, Read: 45120}
	for _, c := range []struct {
		file, line string
		ok         bool
	}{
		{"passwd", "a:x:45101:3000", false}, {"passwd", "b:x:1337:45102", false}, {"passwd", "c:x:1337:45120", false},
		{"group", "d:x:45102:", false}, {"group", "e:x:45120:other", false}, {"group", "f:x:45120:", true}, {"group", "g:x:45200:abc", true},
	} {
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, c.file), []byte(c.line+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := p.checkAccounts(d); (err == nil) != c.ok {
			t.Error(c, err)
		}
	}
}
func TestBubblewrapPreflight(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATH", d)
	if ok, err := bubblewrapAvailable(t.Context()); ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, c := range []struct {
		script   string
		ok, fail bool
	}{
		{"exit 0", true, false},
		{"echo 'bwrap: Creating new namespace failed: Operation not permitted' >&2; exit 1", false, false},
		{"echo 'bwrap: No permissions to create new namespace' >&2; exit 1", false, false},
		{"echo 'bwrap: Creating new namespace failed: Out of memory' >&2; exit 1", false, true},
		{"echo 'read config: permission denied' >&2; exit 1", false, true},
		{"exit 126", false, true},
	} {
		if err := os.WriteFile(filepath.Join(d, "bwrap"), []byte("#!/bin/sh\n"+c.script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if ok, err := bubblewrapAvailable(t.Context()); ok != c.ok || (err != nil) != c.fail {
			t.Error(c, ok, err)
		}
	}
}
func TestUnixPrivateTemporaryAlias(t *testing.T) {
	a := Session{Work: "/a/long/work/path/sessions/A"}
	b := Session{Work: "/a/long/work/path/sessions/B"}
	if len(a.tmpAlias()) > 43 || filepath.Dir(a.tmpAlias()) != "/tmp" || a.tmpAlias() == b.tmpAlias() {
		t.Fatal(a.tmpAlias(), b.tmpAlias())
	}
	if err := a.startIPC(); err != nil {
		t.Fatal("non-Unix session touched", err)
	}
	a.IPC = ipcShm
	if err := a.startIPC(); err == nil {
		t.Fatal("missing identity should fail before mount")
	}
}

func TestNativeMappedPool(t *testing.T) {
	f := filepath.Join(t.TempDir(), "map")
	for _, c := range []struct {
		data string
		ok   bool
	}{
		{"0 0 4294967295\n", true},
		{"45101 50000 1\n45102 51000 2\n45120 52000 1\n", true},
		{"45101 50000 1\n45103 51000 1\n45120 52000 1\n", false},
		{"45101 50000 3\n", false},
		{"", false}, {"1 2 invalid", false},
	} {
		if err := os.WriteFile(f, []byte(c.data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := checkIDMap(f, 45101, 45103, 45120); (err == nil) != c.ok {
			t.Error(c, err)
		}
	}
}
