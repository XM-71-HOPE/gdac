//go:build gdac_unix_lab

package integration

import (
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/packages"
	"golang.org/x/sys/unix"
)

// replay.sh gpu runs ordinary CLI/daemon binaries against a synthetic
// NVIDIA inventory in a networkless guest. No CUDA or device IO here.
func TestUnixSyntheticGPUWorkerLab(t *testing.T) {
	const uuid = "GPU-01234567-0000-0000-0000-000000000042"
	marker, err := os.ReadFile("/proc/driver/gdac-test")
	if os.Getenv("GDAC_UNIX_LAB") != "1" || err != nil || string(marker) != uuid {
		t.Skip("requires the disposable synthetic GPU guest")
	}
	r, node := unixRig(t, true)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	source := node + "/inbox/sample"
	manifest, err := packages.Scan(source)
	must(err)
	digest, _, err := manifest.Identify()
	must(err)
	r.cli("package", "link", source, "sample@1.0.0", "--node", "w", "--expected-digest", digest)
	submit := func(name string) string {
		file := r.file(name+".toml", `name="`+name+`"
[requires]
ram="64 MiB"
exclusive="gpu"
[requires.gpu]
model="NVIDIA Test"
count=1
vram="512 MiB"
[requires.package]
sample={name="sample",version="1.0.0"}
[commands]
start="""
set -eu
test "$CUDA_VISIBLE_DEVICES" = "`+uuid+`"
test -z "${GDAC_CONTROLLER_SENTINEL:-}"
test -z "${SSH_AUTH_SOCK:-}"
test "$(id -u)" -ge 45000
id -u >outputs/uid
exec /usr/bin/python3 -ISB -c '
import os, time
with open("/proc/self/maps") as f: assert f.readline()
with open("inputs/sample/value") as f: assert f.read().strip()=="linked"
try: open("inputs/sample/value","a")
except PermissionError: pass
else: raise RuntimeError("input is writable")
os.chdir(os.environ["GDAC_TMP"])
with open(os.environ["GDAC_INPUTS"]+"/sample/value") as f: assert f.read().strip()=="linked"
os.chdir(os.environ["GDAC_JOB_DIR"])
assert open("/mock/gdac-test").read()==os.environ["CUDA_VISIBLE_DEVICES"]
assert "GDAC_CONTROLLER_SENTINEL" not in os.environ
with open("outputs/pid","w") as f: print(os.getpid(),file=f)
for _ in range(1200):
 if os.path.exists("tmp/stop"): break
 time.sleep(0.1)
else: raise RuntimeError("timeout")
'
"""
interrupt="""
set -eu
kill -0 "$(cat outputs/pid)"
echo "$GDAC_INTERRUPT_REASON" >>outputs/events
touch tmp/stop
"""
resume="""
set -eu
test "$(cat outputs/uid)" = "$(id -u)"
test ! -f tmp/stop
echo resume >>outputs/events
"""
finalize="echo finalize >>outputs/events"
`)
		return strings.Fields(r.cli("submit", file))[0]
	}
	running := func(id string) {
		t.Helper()
		r.wait("v", func(st api.Status) bool {
			j := st.Jobs[id]
			if p := st.Fleet["w"].Prepared[id]; p.Failed {
				t.Fatal(p.Problem)
			}
			if j == nil || j.Latest() == nil {
				return false
			}
			if j.Result != "" {
				t.Log(r.cli("job", id))
				t.Log(r.cli("logs", id))
				t.Fatal("early exit", j.Problem)
			}
			return j.Status() == "running" && unix.Access(node+"/work/outputs/"+id+"/pid", unix.F_OK) == nil
		})
	}
	released := func(id string) *control.Job {
		t.Helper()
		return r.wait("v", func(st api.Status) bool {
			j := st.Jobs[id]
			return j != nil && j.Result != "" && j.Latest() != nil && j.Latest().Released && j.Allocation == nil
		}).Jobs[id]
	}
	// The job receives the assigned UUIDs. It no longer requires an exclusive
	// single-card grant, and processes may inspect their own mappings.
	const second = "GPU-01234567-0000-0000-0000-000000000043"
	paired := strings.Fields(r.cli("submit", "--name", "paired", "--ram", "64MiB", "--vram", "32MiB", "--gpu-count", "2", "--", `test "$(id -u)" = 45000 && echo "$CUDA_VISIBLE_DEVICES" >outputs/cards`))[0]
	pair := released(paired)
	data, err := os.ReadFile(node + "/work/outputs/" + paired + "/cards")
	must(err)
	if pair.Result != control.Succeeded || len(pair.Latest().GPUs) != 2 || strings.TrimSpace(string(data)) != strings.Join(pair.Latest().GPUs, ",") || !strings.Contains(string(data), uuid) || !strings.Contains(string(data), second) {
		t.Fatalf("nonexclusive two-card visibility: %q, allocation %v", data, pair.Latest().GPUs)
	}
	t.Log("ordinary two-card allocation and UUID visibility verified")
	id := submit("training")
	running(id)
	next := strings.Fields(r.cli("submit", "--name", "next", "--exclusive-node", "--ram", "64MiB", "--vram", "32MiB", "--", "exec /bin/true"))[0]
	r.stop("w")
	r.start("w")
	r.wait("v", func(st api.Status) bool {
		return st.Health["w"].Readiness == "ready" && st.Jobs[id].Status() == "running"
	})
	r.cli("pause", id)
	r.wait("v", func(st api.Status) bool { j := st.Jobs[id]; return j.Status() == "paused" && j.Allocation == nil })
	if j := released(next); j.Result != control.Succeeded {
		t.Fatal("successor", j.Result, j.Problem)
	}
	t.Log("exclusive handoff, restart and interrupt passed")
	r.cli("resume", id)
	j := released(id)
	if j.Result != control.Succeeded || len(j.Attempts) != 2 {
		t.Fatal(j.Result, j.Problem)
	}
	r.cli("job", "export", id, r.dir+"/export")
	data, err = os.ReadFile(r.dir + "/export/events")
	must(err)
	if string(data) != "pause\nresume\nfinalize\n" {
		t.Fatalf("events %q", data)
	}
	t.Log("same UID resumed, finalize once")
	id = submit("cancelled")
	running(id)
	r.cli("cancel", id)
	if j := released(id); j.Result != control.Cancelled {
		t.Fatal(j.Result, j.Problem)
	}
	data, err = os.ReadFile(node + "/work/outputs/" + id + "/events")
	must(err)
	if string(data) != "cancel\n" {
		t.Fatalf("cancel events %q", data)
	}
	id = submit("killed")
	running(id)
	r.cli("kill", id)
	released(id)
	t.Log("cancel and forced stop passed")
	id = submit("preempted")
	running(id)
	urgent := strings.Fields(r.cli("submit", r.file("urgent.toml", `name="urgent"
priority=99
[requires]
ram="64 MiB"
exclusive="gpu"
[requires.gpu]
model="NVIDIA Test"
vram="32 MiB"
[commands]
start="exec /bin/true"
`)))[0]
	if j := released(urgent); j.Result != control.Succeeded {
		t.Fatal("urgent", j.Result, j.Problem)
	}
	if j := released(id); j.Result != control.Succeeded || len(j.Attempts) != 2 {
		t.Fatal("automatic resume", j.Result, j.Problem)
	}
	data, err = os.ReadFile(node + "/work/outputs/" + id + "/events")
	must(err)
	if string(data) != "preempt\nresume\nfinalize\n" {
		t.Fatalf("preemption events %q", data)
	}
	t.Log("automatic preemption and recovery after exclusive successor")
	failed := strings.Fields(r.cli("submit", r.file("error.toml", `name="error"
[requires]
ram="64 MiB"
exclusive="gpu"
[requires.gpu]
model="NVIDIA Test"
vram="32 MiB"
[commands]
start="exit 13"
on_failure='echo "$CUDA_VISIBLE_DEVICES" >outputs/failed'
`)))[0]
	if j := released(failed); j.Result != control.Failed {
		t.Fatal("failed", j.Result, j.Problem)
	}
	data, err = os.ReadFile(node + "/work/outputs/" + failed + "/failed")
	must(err)
	if strings.TrimSpace(string(data)) != uuid {
		t.Fatal("failure hook changed identity")
	}
	_, err = packages.Check(source, digest)
	must(err)
	t.Log("failure hook and immutable input verified")
	testWatcherLoss(t, r, node, true)
}
