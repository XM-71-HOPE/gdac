package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
)

func TestPrereleaseTemplateRecoveryT87a(t *testing.T) {
	r := newRig(t, 1)
	for _, d := range []string{"client/templates", "nodes/n0/inbox/data", "nodes/n0/inbox/env"} {
		if err := os.MkdirAll(r.dir+"/deployment/"+d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	add := func(version string) {
		t.Helper()
		const base = "deployment/nodes/n0/inbox/"
		r.file(base+"data/sample", version+"\n")
		r.file(base+"env/gdac.toml", fmt.Sprintf("name=\"env\"\nversion=%q\ntype=\"environment\"\nruntime=\"native\"\n", version))
		for _, name := range []string{"data", "env"} {
			r.cli("package", "import", r.dir+"/"+base+name, name+"@"+version, "--node", "n0")
		}
	}
	add("1.3.0-alpha.2")
	add("1.3.0-alpha.10")
	add("1.2.0")
	// Leader election can precede the first usable resource sample.
	// Preflight must report unknown until the node is ready.
	r.wait("n0", func(s api.Status) bool { return s.Health["n0"].Readiness == "ready" })
	for _, tc := range []struct{ selector, want string }{{"1.*.*", "1.2.0"}, {">=1.0.0, <2.0.0", "1.2.0"}, {"1.*.0-alpha.*", "1.3.0-alpha.10"}} {
		r.file("deployment/client/templates/test.toml", fmt.Sprintf(`name="check-inputs"
[requires]
ram="1 GiB"
[requires.package]
corpus={name="data",version=%[1]q}
[environment]
package="env@%[1]s"
[commands]
start="for i in $(seq 600); do test -f tmp/stop && exit 0; sleep 0.05; done; exit 2"
interrupt="touch tmp/stop"
resume="mkdir -p outputs/copy; cat inputs/corpus/sample | tee outputs/copy/sample"
`, tc.selector))
		var report control.PreflightReport
		raw := r.cli("--json", "check", "@test", "--details")
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err, raw)
		}
		for _, key := range []string{"corpus", "gdac-environment"} {
			if v := report.Nodes["n0"].Inputs[key].Version; v != tc.want {
				t.Fatal(tc, key, v, raw)
			}
		}
	}
	id := strings.Fields(r.cli("submit", "@test"))[0]
	running := r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Status() == "running" })
	locked := running.Jobs[id].Inputs
	if locked["corpus"].Version != "1.3.0-alpha.10" || locked["gdac-environment"].Version != "1.3.0-alpha.10" {
		t.Fatal(locked)
	}
	r.cli("pause", id)
	r.wait("n0", func(s api.Status) bool { j := s.Jobs[id]; return j.Status() == "paused" && j.Allocation == nil })
	add("1.3.0-alpha.11")
	r.cli("resume", id)
	st := r.wait("n0", func(s api.Status) bool { j := s.Jobs[id]; return j.Result != "" && j.Allocation == nil })
	j := st.Jobs[id]
	if j.Result != control.Succeeded || j.Inputs["corpus"] != locked["corpus"] || j.Inputs["gdac-environment"] != locked["gdac-environment"] || r.cli("logs", id) != "1.3.0-alpha.10\n" {
		t.Fatal(j)
	}
	r.reject("job", "publish", id, "copy", "copy@1.3.0-alpha.*")
	const ref = "copy@1.3.0-alpha.x"
	r.cli("job", "publish", id, "copy", ref)
	r.wait("n0", func(st api.Status) bool { return st.Jobs[id].Publications[ref].Status == control.Published })
}
