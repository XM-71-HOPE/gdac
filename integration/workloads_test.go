package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
)

func TestCPUWorkerPublicationT80T83(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(st api.Status) bool {
		return st.Health["n0"].Readiness == "ready" && st.Health["rent"].Readiness == "ready"
	})
	source := r.file("source.toml", `name="tokenize"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[commands]
start="mkdir -p outputs/tokens/sub; echo yes >outputs/tokens/sub/value; echo other >outputs/other"
[publish]
"data/tokens@1.0.0"="tokens"
`)
	target := r.file("train.toml", `name="train"
[requires]
ram="1 GiB"
[requires.gpu]
vram="8 GiB"
[requires.node]
id="n0"
[requires.package]
tokens={name="data/tokens", version="1.0.0"}
[commands]
start="cat inputs/tokens/sub/value"
`)
	r.cli("node", "max-cpu-only-jobs", "rent", "0")
	r.cliExit(1, "check", source)
	const good = "data/tokens@1.0.0"
	const bad = "data/absent@1.0.0"
	r.reject("submit", source, "--publish", good+"=tokens")
	id := strings.Fields(r.cli("submit", source, "--publish", bad+"=absent"))[0]
	r.reject("submit", source, "--name", "another")
	if got := r.cliExit(1, "check", target, "--details", "--auto-transfer"); !strings.Contains(got, id) {
		t.Fatal(got)
	}
	train := strings.Fields(r.cli("submit", target, "--auto-transfer"))[0]
	r.cli("node", "preparation-lookahead", "rent", "0")
	r.cli("node", "max-parallel-preparations", "rent", "2")
	r.cli("node", "instance-retention", "rent", "7d")
	r.cli("node", "auto-gc", "rent", "on")
	r.cli("node", "max-cpu-only-jobs", "rent", "1")
	state := r.wait("n0", func(s api.Status) bool {
		a := s.Jobs[id]
		return a.Result == control.Succeeded && a.Publications[good].Status == control.Published && a.Publications[bad].Status == control.PublishFailed && s.Jobs[train].Result == control.Succeeded
	})
	if got := r.cli("logs", train); got != "yes\n" {
		t.Fatal(got)
	}
	if got := r.cli("job", id); !strings.Contains(got, control.PublishFailed) {
		t.Fatal(got)
	}
	r.cli("--request-id", "one-retry", "job", "retry-publish", id, bad)
	r.cli("--request-id", "one-retry", "job", "retry-publish", id, bad)
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Publications[bad].Status == control.PublishFailed })
	r.cli("job", "abandon-publish", id, bad)
	r.reject("job", "retry-publish", id, bad)
	r.cli("job", "publish", id, "tokens/sub", "data/sub@1.0.0")
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Publications["data/sub@1.0.0"].Status == control.Published })
	r.reject("job", "export", id, r.dir+"/bad", "--path", "../tokens")
	r.cli("job", "export", id, r.dir+"/out", "--path", "tokens/sub")
	r.reject("package", "export", good, r.dir+"/out")
	for _, node := range []string{"rent", "n0"} {
		r.cli("package", "export", good, r.dir+"/"+node+"-export", "--node", node, "--path", "sub")
		r.cli("package", "verify", good, "--node", node)
	}
	for _, dir := range []string{"out", "rent-export", "n0-export"} {
		if got, err := os.ReadFile(r.dir + "/" + dir + "/value"); err != nil || string(got) != "yes\n" {
			t.Fatal(dir, string(got), err)
		}
	}
	inst := state.Jobs[id].Instance
	r.cli("node", "gc", "rent", "--pin", inst)
	if got := r.cli("node", "gc", "rent", "--apply"); !strings.Contains(got, "pinned") {
		t.Fatal(got)
	}
	r.cli("node", "gc", "rent", "--unpin", inst)
	r.cli("node", "gc", "rent", "--apply")
	r.cli("package", "unlink", good, "--node", "rent")
	r.cli("job", "export", id, r.dir+"/after-gc")
	if _, err := os.Stat(r.dir + "/after-gc/tokens/sub/value"); err != nil {
		t.Fatal(err)
	}
}

// The two clients race through the voter. The winner publishes in place on
// Compute and the losing submission cannot leave a secondary reservation.
func TestConcurrentPublicationT83(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("book", "entry", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Health["book"].Presence == "online" })
	const ref = "test/race@1.0.0"
	type result struct {
		name, id string
		err      error
	}
	results := make(chan result, 2)
	for _, name := range []string{"left", "right"} {
		x, err := domain.ParseSpec([]byte(`name="` + name + `"
[requires]
ram="1 GiB"
[commands]
start="mkdir -p outputs/data/empty; echo ready >outputs/data/file"
[publish]
"test/race@1.0.0"="data"
"test/` + name + `@1.0.0"="data"
`))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			var j control.Job
			err := r.client.Call(t.Context(), "n0", "/v1/actions", control.Action{Kind: "submit", RequestID: name, Spec: &x}, &j)
			results <- result{name, j.ID, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || b.err == nil || !strings.Contains(b.err.Error(), ref) {
		t.Fatal(a, b)
	}
	r.wait("n0", func(s api.Status) bool {
		return len(s.Jobs) == 1 && s.Jobs[a.id].Publications[ref].Status == control.Published
	})
	r.cli("job", "publish", a.id, "data", "test/"+b.name+"@1.0.0")
	r.cli("job", "export", a.id, r.dir+"/empty", "--path", "data/empty")
	r.cli("package", "transfer", ref, "--to", "book")
	r.wait("n0", func(s api.Status) bool {
		var cat control.Catalog
		if err := r.client.Call(t.Context(), "n0", "/v1/storage", api.StorageAction{Kind: "storage", Ref: ref}, &cat); err != nil {
			return false
		}
		return cat.Available(ref, "book")
	})
	r.cli("--via", "book", "package", "export", ref, r.dir+"/package", "--node", "book")
	if b, err := os.ReadFile(r.dir + "/package/file"); err != nil || string(b) != "ready\n" {
		t.Fatal(string(b), err)
	}
}

func TestReadOnlyRetentionT81T82(t *testing.T) {
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("uv unavailable")
	}
	r := newRig(t, 1)
	r.cli("node", "auto-gc", "n0", "off")
	r.cli("node", "max-parallel-preparations", "n0", "2")
	r.cli("node", "max-cpu-only-jobs", "n0", "2")
	file := r.file("venv.toml", `name="first"
[requires]
ram="1 GiB"
[environment]
runtime="venv"
writable=false
[commands]
start="python -c 'import sys; print(sys.prefix)' >outputs/prefix"
`)
	one := strings.Fields(r.cli("submit", file))[0]
	two := strings.Fields(r.cli("submit", file, "--name", "second"))[0]
	state := r.wait("n0", func(s api.Status) bool {
		for _, id := range []string{one, two} {
			j := s.Jobs[id]
			if j.Result != control.Succeeded || j.Allocation != nil {
				return false
			}
		}
		return true
	})
	root := filepath.Join(r.dir, "deployment/nodes/n0/work")
	a, b := state.Jobs[one].Instance, state.Jobs[two].Instance
	marker := func(id string) string { return filepath.Join(root, "instances", id, "base") }
	x, err := os.Stat(marker(a))
	if err != nil {
		t.Fatal(err)
	}
	if y, err := os.Stat(marker(b)); err != nil || !os.SameFile(x, y) || a == b {
		t.Fatal("separate instance references expected", err)
	}
	r.cli("node", "gc", "n0", "--pin", b)
	r.cli("node", "gc", "n0", "--apply")
	if _, err := os.Stat(marker(a)); !os.IsNotExist(err) {
		t.Fatal("unprotected instance retained", err)
	}
	if _, err := os.Stat(marker(b)); err != nil {
		t.Fatal("lost protected environment", err)
	}
	r.cli("node", "gc", "n0", "--unpin", b)
	r.cli("node", "gc", "n0", "--apply")
	if dirs, err := os.ReadDir(filepath.Join(root, "bases")); err != nil || len(dirs) != 0 {
		t.Fatal("last reference not released", dirs, err)
	}
	r.cli("job", "export", one, r.dir+"/prefix-out")
}

func TestPublicationExamplesT83(t *testing.T) {
	r := newRig(t, 1)
	r.wait("n0", func(st api.Status) bool { return st.Health["n0"].Readiness == "ready" })
	input := "../examples/tokenize.toml"
	output := "../examples/use-tokens.toml"
	r.cli("check", input)
	r.cliExit(1, "check", output, "--details")
	consumer := strings.Fields(r.cli("submit", output))[0]
	producer := strings.Fields(r.cli("submit", input))[0]
	r.wait("n0", func(s api.Status) bool {
		return s.Jobs[consumer].Result == control.Succeeded && s.Jobs[producer].Publications["demo/tokens@1.0.0"].Status == control.Published
	})
	if b := r.cli("logs", consumer); strings.TrimSpace(b) != "3" {
		t.Fatal(b)
	}
	r.cli("package", "export", "demo/tokens@1.0.0", r.dir+"/tokens")
	if b, err := os.ReadFile(r.dir + "/tokens/words.txt"); err != nil || string(b) != "alpha\nbeta\ngamma\n" {
		t.Fatal(string(b), err)
	}
}
