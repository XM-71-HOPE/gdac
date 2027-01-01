package integration

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
)

//go:embed testdata/python_handoff.py
var pythonHandoff string

// Test the ordinary Bubblewrap path. The experimental Unix worker has a
// separate fixture because it cannot assume a private /dev/shm.
func TestPythonHandoffT91d(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); os.IsNotExist(err) {
		t.Skip("system Python 3 required")
	}
	for _, kind := range []string{"native", "venv"} {
		t.Run(kind, func(t *testing.T) {
			python := "/usr/bin/python3"
			if kind == "venv" {
				if _, err := exec.LookPath("uv"); err != nil {
					t.Skip("uv unavailable")
				}
				python = "python"
			}
			r := newRig(t, 1)
			source := r.dir + "/deployment/nodes/n0/inbox/ipc"
			if err := os.MkdirAll(source, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source+"/probe.py", []byte(pythonHandoff), 0600); err != nil {
				t.Fatal(err)
			}
			r.cli("package", "link", source, "test/ipc@1.0.0")
			file := r.file(kind+".toml", fmt.Sprintf(`name="ipc-%[1]s"
[requires]
ram="1 GiB"
[requires.package]
code={name="test/ipc",version="1.0.0"}
[environment]
runtime="%[1]s"
[commands]
start="exec %[2]s -IB inputs/code/probe.py start"
interrupt="exec %[2]s -IB inputs/code/probe.py interrupt"
resume="exec %[2]s -IB inputs/code/probe.py resume"
finalize="echo done >> outputs/final"
`, kind, python))
			id := strings.Fields(r.cli("submit", file))[0]
			st := r.wait("n0", func(s api.Status) bool {
				j := s.Jobs[id]
				return j != nil && (j.Result != "" || j.Status() == "running" && s.Fleet["n0"].Progress[id+"-a1"] == "listening")
			})
			if st.Jobs[id].Result != "" {
				t.Fatal("job closed before pause", r.cli("logs", id))
			}
			r.cli("pause", id)
			st = r.wait("n0", func(s api.Status) bool {
				j := s.Jobs[id]
				return j.Result != "" || j.StopFailed() || j.Status() == "paused" && j.Allocation == nil
			})
			if j := st.Jobs[id]; j.Result != "" || j.StopFailed() {
				t.Fatal("pause failed", j, r.cli("logs", id))
			}
			r.cli("resume", id)
			st = r.wait("n0", func(s api.Status) bool {
				j := s.Jobs[id]
				return j.Result != "" && j.Allocation == nil && j.Latest().Released && j.Latest().Uncertain == ""
			})
			if j := st.Jobs[id]; j.Result != control.Succeeded || len(j.Attempts) != 2 || !j.Latest().Finalize.OK() {
				t.Fatal("resume failed", j, r.cli("logs", id))
			}
			out := r.dir + "/export-" + kind
			r.cli("job", "export", id, out)
			scratchText(t, out+"/checkpoint", "17")
			scratchText(t, out+"/result", "18")
			scratchText(t, out+"/final", "done\n")
		})
	}
}
