// Package integration builds both programs and exercises actual daemon
// processes on loopback. All jobs use virtual hardware and real Linux shells.
package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/scheduler"
)

type rig struct {
	t      *testing.T
	dir    string
	client *api.Client
	procs  map[string]*exec.Cmd
}

func ports(t *testing.T, n int) []int {
	t.Helper()
	var open []net.Listener
	defer func() {
		for _, l := range open {
			l.Close()
		}
	}()
	var out []int
	for len(out) < n {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, l)
		p := l.Addr().(*net.TCPAddr).Port
		for i := 1; i <= 2; i++ {
			next, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p+i))
			if err != nil {
				break
			}
			open = append(open, next)
			if i == 2 {
				out = append(out, p)
			}
		}
	}
	return out
}

func newRig(t *testing.T, size int) *rig { return buildRig(t, size, true) }

func buildRig(t *testing.T, size int, virtual bool) *rig {
	t.Helper()
	if testing.Short() {
		t.Skip("needs loopback listeners and Linux namespaces")
	}
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bubblewrap required")
	}
	r := &rig{t: t, dir: t.TempDir(), procs: map[string]*exec.Cmd{}}
	args := []string{"build", "-o", r.dir + "/"}
	if os.Getenv("GDAC_RACE_DAEMONS") == "1" {
		args = append(args, "-race")
	}
	build := exec.Command("go", append(args, "../cmd/gdac", "../cmd/gdacd")...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Cleanup(func() {
		for id := range r.procs {
			r.stop(id)
		}
		if t.Failed() {
			files, _ := filepath.Glob(r.dir + "/*.log")
			for _, file := range files {
				b, _ := os.ReadFile(file)
				t.Log(string(b[max(0, len(b)-1600):]))
			}
		}
	})
	var nodes []config.Machine
	for i, p := range ports(t, size) {
		id := fmt.Sprintf("n%d", i)
		nodes = append(nodes, config.Machine{ID: id, Host: "127.0.0.1", Port: p, Virtual: true, Hardware: scheduler.Node{RAM: 64 * domain.GiB, Concurrent: true, GPUs: []domain.GPU{{UUID: "virtual-0", Name: "gpu0", VRAM: 16 * domain.GiB}}}})
	}
	if !virtual {
		for i := range nodes {
			nodes[i].Virtual = false
			nodes[i].Hardware = scheduler.Node{}
		}
	}
	b, _ := json.Marshal(nodes)
	r.file("machines.json", string(b))
	r.cli("init", "--dir", r.dir+"/deployment", "--topology", r.dir+"/machines.json")
	var err error
	r.client, err = api.Open(r.dir + "/deployment/client")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		r.start(n.ID)
	}
	r.wait(nodes[0].ID, func(s api.Status) bool { return s.Leader != "" && len(s.Fleet) == size })
	return r
}

func (r *rig) file(name, content string) string {
	path := filepath.Join(r.dir, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		r.t.Fatal(err)
	}
	return path
}
func (r *rig) start(id string) {
	cmd := exec.Command(r.dir+"/gdacd", "--dir", r.dir+"/deployment/nodes/"+id)
	f, err := os.OpenFile(r.dir+"/"+id+".log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	cmd.Env = append(os.Environ(), "GORACE=halt_on_error=1 atexit_sleep_ms=0")
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.procs[id] = cmd
}
func (r *rig) stop(id string) {
	cmd := r.procs[id]
	if cmd == nil {
		return
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	delete(r.procs, id)
}
func (r *rig) cli(args ...string) string {
	r.t.Helper()
	cmd := exec.Command(r.dir+"/gdac", args...)
	cmd.Env = append(os.Environ(), "GDAC_HOME="+r.dir+"/deployment/client", "GORACE=halt_on_error=1 atexit_sleep_ms=0")
	b, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("%v: %v %s", args, err, b)
	}
	return string(b)
}
func (r *rig) wait(node string, check func(api.Status) bool) api.Status {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(r.t.Context(), 30*time.Second)
	defer cancel()
	var last api.Status
	var lastErr error
	for ctx.Err() == nil {
		short, stop := context.WithTimeout(ctx, 2*time.Second)
		var s api.Status
		lastErr = r.client.Call(short, node, "/v1/status", nil, &s)
		stop()
		if lastErr == nil {
			last = s
			if check(s) {
				return s
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	b, _ := json.Marshal(last)
	r.t.Fatalf("condition timed out: %v %.4800s", lastErr, b)
	return last
}

func TestSubmitPauseResumeFinalize(t *testing.T) {
	r := newRig(t, 1)
	file := r.file("job.toml", `name="cycle"
[requires]
ram="1 GiB"
[requires.gpu]
vram="12 GiB"
[commands]
start="echo 100% > $GDAC_PROGRESS; echo start; for i in $(seq 600); do test -f tmp/stop && break; sleep 0.05; done; echo step >outputs/checkpoint"
interrupt="echo $GDAC_INTERRUPT_REASON; touch tmp/stop"
resume="test ! -f tmp/stop && test -f outputs/checkpoint && echo resumed"
finalize="echo done >outputs/final"
`)
	r.cli("check", file)
	if st := r.wait("n0", func(s api.Status) bool { return true }); len(st.Jobs) != 0 {
		t.Fatal("check submitted a job")
	}
	for range 2 {
		if !strings.Contains(r.cli("--request-id", "same", "submit", file), "job-1") {
			t.Fatal("request not deduplicated")
		}
	}
	r.wait("n0", func(s api.Status) bool {
		return s.Jobs["job-1"].Status() == "running" && s.Fleet["n0"].Progress["job-1-a1"] == "100%"
	})
	r.cli("pause", "job-1")
	r.wait("n0", func(s api.Status) bool { j := s.Jobs["job-1"]; return j.Status() == "paused" && j.Allocation == nil })
	if got := r.cli("gc", "--apply"); !strings.Contains(got, "still eligible") {
		t.Fatal(got)
	}
	r.cli("resume", "job-1")
	st := r.wait("n0", func(s api.Status) bool {
		j := s.Jobs["job-1"]
		return j.Result == control.Succeeded && j.Allocation == nil
	})
	j := st.Jobs["job-1"]
	if len(j.Attempts) != 2 || !j.Latest().Finalize.OK() || len(st.Jobs) != 1 {
		t.Fatal(j)
	}
	if got := r.cli("gc", "--apply"); !strings.Contains(got, "removed instance") {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(r.dir + "/deployment/nodes/n0/work/outputs/job-1/final"); err != nil || string(data) != "done\n" {
		t.Fatal("output missing after gc", err)
	}
	r.cli("fetch", "job-1", r.dir+"/retrieved")
	if data, err := os.ReadFile(r.dir + "/retrieved/final"); err != nil || string(data) != "done\n" {
		t.Fatal("missing fetch", err)
	}
	if err := r.client.Fetch(t.Context(), "n0", "job-1", r.dir+"/retrieved"); err == nil {
		t.Fatal("overwrote output")
	}
	if got := r.cli("logs", "job-1"); got != "resumed\n" {
		t.Fatal(got)
	}
}

func TestLeaderCrashWithRealCommandT10T65(t *testing.T) {
	r := newRig(t, 3)
	st := r.wait("n0", func(s api.Status) bool { return s.Leader != "" })
	old := st.Leader
	other := "n0"
	if old == other {
		other = "n1"
	}
	file := r.file("job.toml", fmt.Sprintf(`name="keep-running"
[requires]
ram="1 GiB"
[requires.node]
id="%s"
[requires.gpu]
vram="8 GiB"
[commands]
start="echo started >> outputs/launches; for i in $(seq 1200); do test -f outputs/finish && break; sleep 0.05; done; cat outputs/launches"
finalize="echo finalized > outputs/final"
`, old))
	r.cli("submit", file)
	r.wait(other, func(s api.Status) bool { j := s.Jobs["job-1"]; return j != nil && j.Status() == "running" })
	r.stop(old)
	st = r.wait(other, func(s api.Status) bool { return s.Leader != "" && s.Leader != old && len(s.Fleet) == 2 })
	if len(st.Jobs["job-1"].Attempts) != 1 {
		t.Fatal("unexpected relaunch")
	}
	path := r.dir + "/deployment/nodes/" + old + "/work/outputs/job-1/"
	if err := os.WriteFile(path+"finish", nil, 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(path + "final"); !os.IsNotExist(err) {
		t.Fatal("unapproved finalize")
	}
	r.start(old)
	st = r.wait(other, func(s api.Status) bool {
		j := s.Jobs["job-1"]
		return j.Result == control.Succeeded && j.Allocation == nil
	})
	launches, err := os.ReadFile(path + "launches")
	if err != nil || string(launches) != "started\n" || len(st.Jobs["job-1"].Attempts) != 1 {
		t.Fatalf("launch count: %s %v", launches, err)
	}
}

func TestPackageTransferAndRetentionT07T68(t *testing.T) {
	r := newRig(t, 2)
	path := r.dir + "/deployment/nodes/n0/inbox/corpus"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"/data", []byte("verified\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ref := "datasets/corpus@1.4.0"
	r.cli("link", path, ref)
	file := r.file("package.toml", `name="transfer"
[requires]
ram="1 GiB"
[requires.node]
id="n1"
[requires.gpu]
vram="8 GiB"
[requires.package]
corpus={name="datasets/corpus",version=">=1.3.0,<2.0.0"}
[commands]
start="cat inputs/corpus/data"
`)
	r.cli("submit", file, "--auto-transfer")
	r.wait("n0", func(st api.Status) bool {
		j := st.Jobs["job-1"]
		return j != nil && j.Result == control.Succeeded && j.Allocation == nil
	})
	if r.cli("logs", "job-1") != "verified\n" {
		t.Fatal("wrong replica")
	}
	if got := r.cli("prune", "--node", "n1", "--auto", "--apply"); !strings.Contains(got, "writable") {
		t.Fatal(got)
	}
	if out := r.cli("transfer", ref, "--to", "n1"); !strings.Contains(out, `"done": true`) {
		t.Fatal(out)
	}
	r.cli("import", path, ref)
	if got := r.cli("prune", "--node", "n1", "--auto", "--apply"); !strings.Contains(got, "removed replica") {
		t.Fatal(got)
	}
	if _, err := os.Stat(path + "/data"); err != nil {
		t.Fatal("removed source", err)
	}
}

func TestNVIDIAProbe(t *testing.T) {
	if os.Getenv("GDAC_TEST_NVIDIA") != "1" {
		t.Skip("opt-in real NVIDIA identity check")
	}
	r := buildRig(t, 1, false)
	file := r.file("probe.toml", `name="device-probe"
[requires]
ram="128 MiB"
[requires.gpu]
vram="64 MiB"
[commands]
start="""
set -eu
nvidia-smi --query-gpu=uuid --format=csv,noheader
echo "$CUDA_VISIBLE_DEVICES"
"""
`)
	r.cli("submit", file)
	st := r.wait("n0", func(st api.Status) bool {
		j := st.Jobs["job-1"]
		return j != nil && j.Result != "" && j.Allocation == nil
	})
	j := st.Jobs["job-1"]
	log := r.cli("logs", "job-1")
	if j.Result != control.Succeeded || !strings.Contains(log, j.Latest().GPUs[0]+"\n"+j.Latest().GPUs[0]) {
		t.Fatalf("device identity check: %s: %s", j.Result, log)
	}
}

func TestPreemptAndResume(t *testing.T) {
	r := newRig(t, 1)
	file := r.file("training.toml", `name="training"
priority=1
[requires]
ram="1 GiB"
[requires.gpu]
vram="12 GiB"
[commands]
start="for i in $(seq 600); do test -f tmp/stop && break; sleep 0.05; done; echo saved >outputs/step"
interrupt="echo $GDAC_INTERRUPT_REASON; touch tmp/stop"
resume="test -s outputs/step && echo resumed"
`)
	r.cli("submit", file)
	r.wait("n0", func(st api.Status) bool { return st.Jobs["job-1"].Status() == "running" })
	top := r.file("urgent.toml", `name="urgent"
priority=3
[requires]
ram="1 GiB"
[requires.gpu]
vram="10 GiB"
[commands]
start="echo rendering; sleep 0.5"
`)
	r.cli("submit", top)
	st := r.wait("n0", func(st api.Status) bool {
		j := st.Jobs["job-1"]
		return j.Result == control.Succeeded && st.Jobs["job-2"].Result == control.Succeeded
	})
	j := st.Jobs["job-1"]
	if len(j.Attempts) != 2 || j.Attempts[0].Interrupted != "preempt" || len(j.Attempts[0].Stops) != 1 {
		t.Fatalf("wrong handoff: %+v", j)
	}
	if got := r.cli("logs", "job-1", j.Attempts[0].Stop().ID); got != "preempt\n" {
		t.Fatal(got)
	}
}

func TestRevokedNodeAndClientFailoverT13(t *testing.T) {
	r := newRig(t, 3)
	root := r.dir + "/deployment"
	files := identity.In(root + "/nodes/n0/api")
	cfg, err := files.TLS()
	if err != nil {
		t.Fatal(err)
	}
	identity.RequirePeer(cfg, "node-n1")
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}}
	var options config.Client
	if err := local.Read(root+"/client/config.json", &options); err != nil {
		t.Fatal(err)
	}
	url := options.Endpoints["n1"]
	for _, path := range []string{"/v1/status", "/v1/peer/file/no-grant?entry=0"} {
		resp, err := client.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Fatal(resp.Status)
		}
	}
	r.stop("n0")
	r.wait("", func(s api.Status) bool { return len(s.Fleet) == 2 && s.Leader != "" })
	r.cli("revoke", "--dir", root, "n0")
	r.cli("revoke", "--dir", root, "n0")
	if resp, err := client.Get(url + "/v1/status"); err == nil {
		resp.Body.Close()
		t.Fatal("revoked client received an HTTP response")
	}
	// The default endpoint is down. The same receipt must survive failover.
	file := r.file("tiny.toml", "name='tiny'\n[requires]\nram='1GiB'\n[requires.gpu]\nvram='1GiB'\n[commands]\nstart='true'\n")
	for range 2 {
		r.cli("--request-id", "survivor", "submit", file)
	}
	r.wait("", func(s api.Status) bool { return len(s.Jobs) == 1 && s.Jobs["job-1"].Result == control.Succeeded })
}

func TestRepairAfterPauseT61(t *testing.T) {
	r := newRig(t, 2)
	const ref = "datasets/text@1.3.0"
	src := r.dir + "/deployment/nodes/n0/inbox/text"
	if err := os.MkdirAll(src, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src+"/sample", []byte("clean\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r.cli("import", src, ref)
	job := r.file("repair.toml", `name="repair"
auto_transfer=true
[requires]
ram="1 GiB"
[requires.node]
id="n1"
[requires.gpu]
vram="12 GiB"
[requires.package]
corpus={name="datasets/text",version=">=1.0.0,<2.0.0"}
[commands]
start="cat inputs/corpus/sample; for i in $(seq 600); do test -f tmp/stop && break; sleep 0.05; done"
interrupt="touch tmp/stop"
resume="cat inputs/corpus/sample"
`)
	r.cli("submit", job)
	st := r.wait("n0", func(st api.Status) bool { return st.Jobs["job-1"].Status() == "running" })
	input := st.Jobs["job-1"].Inputs["corpus"]
	r.cli("pause", "job-1")
	r.wait("n0", func(st api.Status) bool { j := st.Jobs["job-1"]; return j.Status() == "paused" && j.Allocation == nil })
	dst := r.dir + "/deployment/nodes/n1/packages/objects/" + input.Digest + "/sample"
	if err := os.WriteFile(dst, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	r.cli("resume", "job-1")
	st = r.wait("n0", func(st api.Status) bool { j := st.Jobs["job-1"]; return j.Result != "" && j.Allocation == nil })
	j := st.Jobs["job-1"]
	if j.Result != control.Succeeded || j.Inputs["corpus"] != input || r.cli("logs", j.ID) != "clean\n" {
		t.Fatalf("incorrect repair: %+v", j)
	}
}

// A and C could fit concurrently but restoring A would force a second
// checkpoint when B returns. Verify the strict rule with actual processes.
func TestNestedPreemptionT31(t *testing.T) {
	r := newRig(t, 1)
	launch := func(name string, priority, memory int) {
		file := r.file(name+".toml", fmt.Sprintf(`name="%s"
priority=%d
[requires]
ram="1 GiB"
[requires.gpu]
vram="%d GiB"
[commands]
start="for i in $(seq 1200); do test -f tmp/yield -o -f outputs/exit && exit 0; sleep 0.05; done; exit 2"
interrupt="echo $GDAC_INTERRUPT_REASON >> outputs/yields; touch tmp/yield"
resume="test ! -f tmp/yield || exit 3; for i in $(seq 1200); do test -f outputs/exit && exit 0; sleep 0.05; done; exit 2"
`, name, priority, memory))
		r.cli("submit", file)
	}
	end := func(id string) {
		if err := os.WriteFile(r.dir+"/deployment/nodes/n0/work/outputs/"+id+"/exit", nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	await := func(id string) api.Status {
		return r.wait("n0", func(st api.Status) bool { return st.Jobs[id] != nil && st.Jobs[id].Status() == "running" })
	}
	launch("A", 1, 12)
	await("job-1")
	launch("B", 2, 14)
	await("job-2")
	launch("C", 3, 4)
	st := await("job-3")
	for _, id := range []string{"job-1", "job-2"} {
		j := st.Jobs[id]
		if !j.Suspended() || len(j.Attempts) != 1 || j.Allocation == nil || len(j.Allocation.WaitsFor) != 1 {
			t.Fatalf("unprotected %s: %+v", id, j)
		}
	}
	if peak := st.Plan.Nodes["n0"].Peak.VRAM["virtual-0"]; peak != 14*domain.GiB {
		t.Fatal(peak)
	}
	end("job-3")
	st = await("job-2")
	if len(st.Jobs["job-1"].Attempts) != 1 || len(st.Jobs["job-2"].Attempts) != 2 {
		t.Fatal("wrong recovery order")
	}
	end("job-2")
	st = await("job-1")
	if len(st.Jobs["job-1"].Attempts) != 2 || st.Jobs["job-2"].Result != control.Succeeded {
		t.Fatal("wrong return after B")
	}
	end("job-1")
	r.wait("n0", func(st api.Status) bool {
		return st.Jobs["job-1"].Result == control.Succeeded && st.Jobs["job-1"].Allocation == nil
	})
	for _, id := range []string{"job-1", "job-2"} {
		data, err := os.ReadFile(r.dir + "/deployment/nodes/n0/work/outputs/" + id + "/yields")
		if err != nil || string(data) != "preempt\n" {
			t.Fatal(id, string(data), err)
		}
	}
}
