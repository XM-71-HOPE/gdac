package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
)

// Read stdout independently from diagnostics, including negative verdicts.
func (r *rig) cliExit(code int, args ...string) string {
	r.t.Helper()
	cmd := exec.Command(r.dir+"/gdac", args...)
	cmd.Env = append(os.Environ(), "GDAC_HOME="+r.dir+"/deployment/client", "GORACE=halt_on_error=1 atexit_sleep_ms=0")
	out, err := cmd.Output()
	if code == 0 && err == nil {
		return string(out)
	}
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != code || len(exit.Stderr) == 0 {
		r.t.Fatalf("%v: expected exit %d, got %v, stdout %s", args, code, err, out)
	}
	if len(args) > 0 && args[0] == "--json" {
		var payload struct {
			Error struct {
				Code    string
				Message string
			}
		}
		if err := json.Unmarshal(exit.Stderr, &payload); err != nil || payload.Error.Code == "" || payload.Error.Message == "" {
			r.t.Fatalf("invalid diagnostic: %s", exit.Stderr)
		}
		if code == 1 && args[1] == "check" && payload.Error.Code != "no_match" {
			r.t.Fatalf("wrong check code: %s", exit.Stderr)
		}
	}
	return string(out)
}

func TestWorkerWaitReasonsT08T14(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("rented", "worker", ports(t, 1)[0])
	r.wait("n0", func(st api.Status) bool {
		return st.Health["n0"].Readiness == "ready" && st.Health["rented"].Readiness == "ready"
	})
	file := r.file("waiting.toml", `name="waiting"
[requires]
ram="1 GiB"
[requires.node]
id="rented"
[requires.gpu]
vram="8 GiB"
[requires.package]
tiles={name="data/tiles",version=">=1.1.0, <2.0.0"}
[commands]
start=":"
`)
	var checks map[string]string
	if err := json.Unmarshal([]byte(r.cliExit(1, "--json", "check", file)), &checks); err != nil {
		t.Fatal(err)
	}
	if checks["n0"] != `requires node "rented"` || checks["rented"] != "missing data/tiles >=1.1.0, <2.0.0" {
		t.Fatal(checks)
	}
	id := strings.Fields(r.cli("submit", file))[0]
	for _, out := range []string{r.cli("job", id), r.cli("plan", "--live")} {
		for node, why := range checks {
			if !strings.Contains(out, node+": "+why) {
				t.Errorf("missing %s diagnostic from check in %s", node, out)
			}
		}
	}
	r.cli("cancel", id)
}

func TestVerifyExitStatusAndCheckT14(t *testing.T) {
	r := newRig(t, 1)
	path := r.dir + "/deployment/nodes/n0/inbox/sample"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path+"/data", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const ref = "test/sample@1.0.0"
	write("original")
	r.cli("package", "link", path, ref)
	// A registration can become visible before the first hardware sample.
	r.wait("n0", func(st api.Status) bool { return st.Health["n0"].Readiness == "ready" })
	file := r.file("candidates.toml", `name="preview"
[requires]
ram="1 GiB"
[requires.gpu]
vram="1 GiB"
[requires.package]
second={name="test/sample",version=">=1.0.0"}
first={name="test/sample",version="1.0.0"}
[commands]
start=":"
`)
	if got := r.cli("check", file); !strings.Contains(got, "first="+ref+", second="+ref) {
		t.Fatal("missing per-alias candidates", got)
	}
	r.cli("package", "verify", ref)
	write("changed")
	for _, args := range [][]string{{"package", "verify", ref}, {"--json", "package", "verify", ref}} {
		cmd := exec.Command(r.dir+"/gdac", args...)
		cmd.Env = append(os.Environ(), "GDAC_HOME="+r.dir+"/deployment/client", "GORACE=halt_on_error=1 atexit_sleep_ms=0")
		out, err := cmd.Output()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 1 || !strings.Contains(string(exit.Stderr), "Verification failed") {
			t.Errorf("%v: expected verification failure, got %v, %s", args, err, out)
		}
		var rep control.Replica
		if err := json.Unmarshal(out, &rep); err != nil || !strings.Contains(rep.Invalid, "manifest mismatch") {
			t.Errorf("%v: expected invalid replica JSON, got %s (%v)", args, out, err)
		}
	}
	if got := r.cliExit(1, "check", file); !strings.Contains(got, "missing test/sample 1.0.0") {
		t.Fatal("invalid replica still available", got)
	}
	// Pin returns the same replica type, but the pin operation succeeded.
	r.cli("package", "pin", ref)
	write("original")
	if got := r.cli("--json", "package", "verify", ref); strings.Contains(got, `"invalid"`) {
		t.Fatal("repaired replica still invalid", got)
	}
}

func TestPreflightTransfersAndStorageT08T14T22T30(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool {
		return s.Health["rent"].Readiness == "ready" && s.Health["n0"].Readiness == "ready"
	})
	path := r.dir + "/deployment/nodes/n0/inbox/demo"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"/value", []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	const ref = "audit/demo@1.0.0"
	r.cli("package", "import", path, ref)
	const spec = `name="remote"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[requires.gpu]
vram="8 GiB"
[requires.package]
input={name="audit/demo",version="1.0.0"}
[commands]
start="cat inputs/input/value >outputs/result"
`
	file := r.file("job.toml", spec)
	auto := r.file("auto.toml", "auto_transfer=true\n"+spec)
	verify := func(code int, result, why string, args ...string) {
		t.Helper()
		out := r.cliExit(code, append([]string{"--json", "check", "--details"}, args...)...)
		var p control.PreflightReport
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatal(err, out)
		}
		n := p.Nodes["rent"]
		i := n.Inputs["input"]
		if n.Result != result || i.Code != why || i.Name != "audit/demo" || (result == "transferable" && (i.Source != "n0" || i.Version != "1.0.0" || !strings.Contains(n.Reason, "transfer from n0"))) {
			t.Fatal(out)
		}
	}
	verify(1, "blocked", "missing_local", file)
	verify(0, "transferable", "transfer", file, "--auto-transfer")
	verify(0, "transferable", "transfer", auto)
	r.cli("node", "auto-transfer", "rent", "off")
	verify(1, "blocked", "destination_disabled", auto)
	r.cli("node", "auto-transfer", "rent", "on")
	r.cli("package", "allow-auto", ref, "false")
	verify(1, "blocked", "package_disabled", auto)
	r.cli("package", "allow-auto", ref, "true")
	for _, pair := range [][2]string{{"--exclusive", "--exclusive-node"}, {"--exclusive-node", "--exclusive"}} {
		for _, cmd := range []string{"check", "submit"} {
			if msg := r.reject(cmd, file, pair[0], pair[1]); !strings.Contains(msg, "choose either") {
				t.Fatal(msg)
			}
		}
	}
	if got := r.cliExit(2, "--json", "check", r.file("bad.toml", "[invalid")); got != "" {
		t.Fatal(got)
	}
	if got := r.cliExit(1, "--request-id", "old-pin", "package", "pin", ref); got != "" {
		t.Fatal(got)
	}
	for _, args := range [][]string{
		{"package", "prune", ref, "--apply", "--dry-run"},
		{"package", "prune", ref, "--dry-run", "--apply"},
		{"package", "prune", "--auto", "--apply", "--node", ""},
		{"package", "prune", "--auto", "--node", "--dry-run", "--apply"},
	} {
		r.reject(args...)
	}
	// An empty worker selection must never fall back to the serving voter.
	r.cli("--via", "n0", "package", "prune", ref, "--node", "rent", "--apply")
	r.cli("package", "prune", "--node", "rent", "--auto", "--apply")
	catalog := func(args ...string) control.Catalog {
		t.Helper()
		var c control.Catalog
		out := r.cli(append([]string{"--json", "--via", "n0", "package", "list"}, args...)...)
		if err := json.Unmarshal([]byte(out), &c); err != nil || c.Versions[ref] == nil {
			t.Fatal(err, out)
		}
		return c
	}
	c := catalog()
	if len(c.Transfers) != 0 || c.Versions[ref].Replicas["n0"].Pinned || len(c.Versions[ref].Replicas) != 1 || len(r.wait("n0", func(s api.Status) bool { return true }).Jobs) != 0 {
		t.Fatal("preflight or rejected flags changed network state", c)
	}
	id := strings.Fields(r.cli("--request-id", "run-once", "submit", file, "--auto-transfer"))[0]
	if got := strings.Fields(r.cli("--request-id", "run-once", "submit", file, "--auto-transfer"))[0]; got != id {
		t.Fatal(got)
	}
	if msg := r.reject("--json", "--request-id", "run-once", "submit", file); !strings.Contains(msg, `"code":"request_id_conflict"`) || !strings.Contains(msg, `"request_id":"run-once"`) {
		t.Fatal(msg)
	}
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Result == control.Succeeded })
	r.cli("package", "allow-auto", ref, "false")
	verify(0, "ready", "local", file, "--name", "again")
	c = catalog("--node", "rent")
	if len(c.Versions[ref].Replicas) != 1 || c.Versions[ref].Replicas["rent"].Origin != "auto" || len(catalog().Versions[ref].Replicas) != 2 {
		t.Fatal("wrong storage filter", c)
	}
	var done control.Transfer
	out := r.cli("--json", "package", "transfer", ref, "--to", "rent")
	if err := json.Unmarshal([]byte(out), &done); err != nil || !done.Done || done.Error != "" || done.ID != "" {
		t.Fatal(err, out)
	}
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Latest().Released })
	if got := r.cli("node", "gc", "rent"); !strings.Contains(got, "eligible") {
		t.Fatal(got)
	}
	if got := r.cli("node", "gc", "rent", "--apply"); !strings.Contains(got, "removed instance") {
		t.Fatal(got)
	}
	r.cli("--via", "n0", "package", "verify", ref, "--node", "rent")
	if got := r.cli("package", "prune", "--node", "rent", "--auto", "--apply"); !strings.Contains(got, "removed replica") {
		t.Fatal(got)
	}
	if len(catalog().Versions[ref].Replicas) != 1 {
		t.Fatal("worker cleanup touched wrong replica")
	}

}
