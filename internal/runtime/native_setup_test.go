package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativePolicyRequiresExplicitOptIn(t *testing.T) {
	node := t.TempDir()
	b := Backend{Node: "w", Root: filepath.Join(node, "work")}
	t.Setenv("PATH", node)
	t.Setenv("GDAC_UNIX_GPU_LAB", "1")
	for _, name := range []string{"runtime-unix.json", "runtime-native.json", "runtime-native-gpu.json"} {
		if err := os.WriteFile(filepath.Join(node, name), []byte(`{"allow_unix":true}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if backend, err := b.Probe(t.Context(), "native"); backend != "" || err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatal(backend, err)
	}
	if err := b.PrepareInstance(t.Context(), Instance{Job: "j", ID: "i"}); err == nil {
		t.Fatal("implicit host command")
	}
	if _, err := os.Stat(b.Root); !os.IsNotExist(err) {
		t.Fatal("changed disk on rejection", err)
	}
}

func TestBuiltinProbes(t *testing.T) {
	node := t.TempDir()
	t.Setenv("PATH", node)
	t.Setenv("DOCKER_HOST", "unix:///test-only/daemon.sock")
	b := Backend{Node: "w", Root: filepath.Join(node, "work"), AllowUnsandboxed: true}
	for _, kind := range []string{"docker", "venv", "other"} {
		if backend, err := b.Probe(t.Context(), kind); err == nil || backend != "" {
			t.Fatalf("%s: %q %v", kind, backend, err)
		}
	}
	for _, name := range []string{"bwrap", "uv", "docker"} {
		script := "#!/bin/sh\nexit 0"
		if name == "docker" {
			script = "#!/bin/sh\ntest \"$1\" = version && test \"$DOCKER_HOST\" = unix:///test-only/daemon.sock"
		}
		if err := os.WriteFile(filepath.Join(node, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for kind, want := range map[string]string{"native": "bubblewrap", "venv": "bubblewrap", "docker": "docker"} {
		if backend, err := b.Probe(t.Context(), kind); err != nil || backend != want {
			t.Fatalf("%s: %q %v", kind, backend, err)
		}
	}
	if err := os.WriteFile(filepath.Join(node, "bwrap"), []byte("#!/bin/sh\necho sensitive >&2\nexit 1"), 0700); err != nil {
		t.Fatal(err)
	}
	if backend, err := b.Probe(t.Context(), "native"); backend != "" || err == nil || err.Error() != "Bubblewrap check failed" {
		t.Fatal("unexpected diagnostic", backend, err)
	}
	if _, err := os.Stat(b.Root); !os.IsNotExist(err) {
		t.Fatal("probe modified disk", err)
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
	a.Unix = &jobIdentity{45101, 45120}
	if err := a.startIPC(); err == nil {
		t.Fatal("invalid scratch path accepted")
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
