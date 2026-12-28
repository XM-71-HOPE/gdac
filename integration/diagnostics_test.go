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

func TestWorkerWaitReasonsT08T14(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("rented", "worker", ports(t, 1)[0])
	r.wait("n0", func(st api.Status) bool { return st.Fleet.Live("n0") && st.Fleet.Live("rented") })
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
	if err := json.Unmarshal([]byte(r.cli("--json", "check", file)), &checks); err != nil {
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
	r.cli("link", path, ref)
	// A registration can become visible before the first hardware sample.
	r.wait("n0", func(st api.Status) bool { return st.Fleet.Live("n0") })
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
	r.cli("verify", ref)
	write("changed")
	for _, args := range [][]string{{"verify", ref}, {"--json", "verify", ref}} {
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
	if got := r.cli("check", file); !strings.Contains(got, "missing test/sample 1.0.0") {
		t.Fatal("invalid replica still available", got)
	}
	// Pin returns the same replica type, but the pin operation succeeded.
	r.cli("pin", ref, "true")
	write("original")
	if got := r.cli("--json", "verify", ref); strings.Contains(got, `"invalid"`) {
		t.Fatal("repaired replica still invalid", got)
	}
}
