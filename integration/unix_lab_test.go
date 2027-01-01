//go:build gdac_unix_lab

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/local"
	"gdac/internal/packages"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
	"golang.org/x/sys/unix"
)

// Run the prebuilt test beside gdac and gdacd, inside a disposable VM or
// container with exclusive use of numeric IDs 45101..45116 and GID 45120.
func TestUnixWorkerLab(t *testing.T) {
	if os.Getenv("GDAC_UNIX_LAB") != "1" {
		t.Skip("requires a disposable test container")
	}
	r, node := unixRig(t, false)
	root := r.dir
	inbox := node + "/inbox"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	m, err := packages.Scan(inbox + "/sample")
	must(err)
	if os.Getenv("GDAC_UNIX_QEMU") == "1" {
		t.Run("storage", testUnixStorageT92b)
		r.cliExit(1, "node", "allow-unsandboxed", "off", "--dir", node)
		var cfg config.Node
		must(local.Read(node+"/config.json", &cfg))
		if !cfg.AllowUnsandboxed {
			t.Fatal("changed a running Worker's policy")
		}
		// Temporarily make only our fixture's parent private. A refresh
		// updates the online Worker and propagates to the voter. Rechecking
		// Native alone must not overwrite the other startup observations.
		must(os.Chmod(root, 0700))
		checkRuntime(t, r, node, "unavailable")
		state := r.wait("v", func(s api.Status) bool {
			return s.Fleet["w"].Runtimes["native"].Status == "unavailable"
		})
		if state.Fleet["w"].Runtimes["venv"].Status != "available" {
			t.Fatal("checking Native discarded the venv probe")
		}
		must(os.Chmod(root, 0710))
		r.cli("runtime", "check", "--all", "--dir", node)
		r.wait("v", func(s api.Status) bool {
			probes := s.Fleet["w"].Runtimes
			return probes["native"].Status == "available" && probes["venv"].Status == "available" && probes["docker"].Status == "unavailable"
		})
		t.Log("single-runtime and full refresh reached the voter without restarting the Worker")
	}
	digest, _, err := m.Identify()
	must(err)
	r.cli("package", "link", inbox+"/sample", "fixture@1.0.0", "--node", "w", "--expected-digest", digest)
	spec := r.file("job.toml", `name="unix-fixture"
[requires]
ram="64 MiB"
[requires.node]
id="w"
[requires.package]
sample={name="fixture",version="1.0.0"}
[commands]
start="""
set -eu
test "$(id -u)" = 45101
test "$(id -g)" = 45101
test "$GDAC_JOB_DIR" = "$PWD"
test -z "$CUDA_VISIBLE_DEVICES"
test -z "${GDAC_CONTROLLER_SENTINEL:-}"
test ! -r .control/binding
test ! -r ../../../config.json
test -z "${SSH_AUTH_SOCK:-}"
test "$(cat inputs/sample/value)" = linked
test -f inputs/sample/../other
test "$(cat inputs/sample/../other)" = undeclared
if (echo bad >> inputs/sample/value) 2>/dev/null; then exit 22; fi
cd "$GDAC_INPUTS/sample"
cat value > "$GDAC_TMP/read"
/bin/sh -ec 'test "$(cat ../other)" = undeclared; cat "$GDAC_TMP/read" > "$GDAC_OUTPUTS/result"'
cd "$GDAC_JOB_DIR"
echo "$GDAC_NODE_ID" >>outputs/result
"""
finalize="echo finalized >> outputs/result"
`)
	t.Log(r.cli("check", spec))
	if len(r.wait("v", func(s api.Status) bool { return true }).Jobs) != 0 {
		t.Fatal("check enqueued a job")
	}
	id := strings.Fields(r.cli("submit", spec))[0]
	t.Log("submitted", id)
	st := r.wait("v", func(s api.Status) bool {
		j := s.Jobs[id]
		return j != nil && j.Result != "" && j.Latest() != nil && j.Latest().Released && j.Allocation == nil
	})
	job := st.Jobs[id]
	if len(st.Jobs) != 1 || job.Result != control.Succeeded || len(job.Attempts) != 1 || job.Latest().Node != "w" || job.Allocation != nil {
		t.Log(r.cli("job", id))
		t.Log(r.cli("logs", id))
		t.Fatalf("unexpected result %s, jobs=%d attempts=%d node=%s", job.Result, len(st.Jobs), len(job.Attempts), job.Latest().Node)
	}
	r.cli("job", "export", id, root+"/out")
	data, err := os.ReadFile(root + "/out/result")
	must(err)
	if string(data) != "linked\nw\nfinalized\n" {
		t.Fatalf("export mismatch %q", data)
	}
	_, err = packages.Check(inbox+"/sample", digest)
	must(err)
	for path, mode := range map[string]os.FileMode{inbox + "/sample": 0750, inbox + "/sample/value": 0640, inbox + "/other": 0640} {
		var info unix.Stat_t
		must(unix.Lstat(path, &info))
		if info.Mode&07777 != uint32(mode) || info.Uid != 0 || info.Gid != 45120 {
			t.Fatalf("changed link permissions on %s", path)
		}
	}
	t.Log("one released CPU attempt, link unchanged, child and finalize output verified")

	if os.Getenv("GDAC_UNIX_EXTENDED") != "1" && os.Getenv("GDAC_UNIX_NATIVE_EXTENDED") != "1" {
		return
	}
	done := func(id string) *control.Job {
		t.Helper()
		st := r.wait("v", func(s api.Status) bool {
			j := s.Jobs[id]
			return j != nil && j.Result != "" && j.Latest() != nil && j.Latest().Released && j.Allocation == nil
		})
		if j := st.Jobs[id]; j.Result != control.Succeeded {
			t.Log(r.cli("job", id))
			t.Log(r.cli("logs", id))
			t.Fatalf("unexpected result %s", j.Result)
		}
		return st.Jobs[id]
	}
	prefix := func(id string) []string {
		data, e := os.ReadFile(node + "/work/outputs/" + id + "/prefix")
		must(e)
		return strings.Fields(string(data))
	}
	if os.Getenv("GDAC_UNIX_EXTENDED") == "1" {
		env := r.file("env.toml", `name="test-env"
[requires]
ram="64 MiB"
[environment]
runtime="venv"
writable=false
[commands]
start="""
set -e
python -c 'import sys,os; assert sys.prefix==os.environ["VIRTUAL_ENV"]; print(sys.prefix,os.getuid())' > outputs/prefix
if (echo no > "$VIRTUAL_ENV/forbidden") 2>/dev/null; then exit 25; fi
"""
`)
		one := strings.Fields(r.cli("submit", env))[0]
		two := strings.Fields(r.cli("submit", env, "--name", "second-env"))[0]
		done(one)
		done(two)
		a, b := prefix(one), prefix(two)
		if len(a) != 2 || len(b) != 2 || a[0] != b[0] || a[1] == b[1] {
			t.Fatal("bad shared venv", a, b)
		}
		t.Log("shared Python venv, two independent identities", a, b)
		writable := r.file("private.toml", `name="private-env"
[requires]
ram="64 MiB"
[environment]
runtime="venv"
writable=true
[commands]
start="""
set -eu
python -c 'import sys; print(sys.prefix)' >outputs/prefix
echo yes >"$VIRTUAL_ENV/marker"
"""
finalize='test "$(cat "$VIRTUAL_ENV/marker")" = yes'
`)
		private := strings.Fields(r.cli("submit", writable))[0]
		done(private)
		if prefix(private)[0] == a[0] {
			t.Fatal("private venv shared a writable path")
		}
		t.Log("private venv writes visible to finalize")
	}

	// Use a separate package object, never adjust the linked source.
	r.cli("package", "import", inbox+"/sample", "object@1.0.0", "--node", "w", "--expected-digest", digest)
	spec = r.file("cycle.toml", `name="cycle"
[requires]
ram="64 MiB"
[requires.package]
data={name="object",version="1.0.0"}
[commands]
start="""
set -eu
test "$(cat inputs/data/value)" = linked
if (echo broken >inputs/data/value) 2>/dev/null; then exit 24; fi
id -u >outputs/before
echo $$ >tmp/pid
i=0
while test ! -f tmp/stop; do sleep 0.1; i=$((i+1)); test "$i" -lt 450; done
"""
interrupt="""
set -eu
test "$GDAC_INTERRUPT_REASON" = pause
kill -0 "$(cat tmp/pid)"
touch tmp/stop
"""
resume="""
set -e
test ! -e tmp/stop
test "$(cat outputs/before)" = "$(id -u)"
test "$(cat inputs/data/value)" = linked
touch outputs/resumed
"""
finalize="test -f outputs/resumed"
`)
	cycle := strings.Fields(r.cli("submit", spec))[0]
	r.wait("v", func(st api.Status) bool {
		j := st.Jobs[cycle]
		if j == nil || j.Status() != "running" {
			return false
		}
		b, _ := os.ReadFile(node + "/work/sessions/" + j.Latest().ID + "/tmp/pid")
		return len(b) > 0
	})
	r.stop("w")
	guest := os.Getenv("GDAC_UNIX_QEMU") == "1"
	if guest {
		t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	}
	r.start("w")
	r.wait("v", func(st api.Status) bool {
		return st.Health["w"].Readiness == "ready" && st.Jobs[cycle].Status() == "running"
	})
	r.cli("pause", cycle)
	r.wait("v", func(st api.Status) bool { j := st.Jobs[cycle]; return j.Status() == "paused" && j.Allocation == nil })
	if guest {
		// T92a. Simulate a successful Bubblewrap probe, never a command.
		// The paused Unix instance must wait while its UID cannot reach
		// the node, even though Native is available for new jobs.
		must(os.WriteFile(root+"/bwrap", []byte("#!/bin/sh\nfor arg do :; done\ntest \"$arg\" = /bin/true\n"), 0700))
		must(os.Chmod(root, 0700))
		r.cli("runtime", "check", "native", "--dir", node)
		r.wait("v", func(st api.Status) bool {
			return st.Fleet["w"].Runtimes["native"].Backend == "bubblewrap"
		})
	}
	r.cli("resume", cycle)
	if guest {
		s := r.wait("v", func(st api.Status) bool {
			return st.Fleet["w"].Prepared[cycle].Problem == control.InstanceUnavailable || len(st.Jobs[cycle].Attempts) > 1
		})
		if j := s.Jobs[cycle]; j.Result != "" || j.Allocation != nil || len(j.Attempts) != 1 {
			t.Fatalf("dispatched or closed while Unix unavailable: status=%s attempts=%d", j.Status(), len(j.Attempts))
		}
		must(os.Chmod(root, 0710))
		r.cli("runtime", "check", "native", "--dir", node)
	}
	if j := done(cycle); len(j.Attempts) != 2 {
		t.Fatalf("unexpected attempt count after resume: %d", len(j.Attempts))
	}
	if guest {
		must(os.Remove(root + "/bwrap"))
		checkRuntime(t, r, node, "available")
		t.Log("Unix instance waited and resumed under the original UID while a simulated Bubblewrap probe succeeded")
	}
	t.Log("import, controller restart, same-job signaling, pause and resume verified")
	failure := strings.Fields(r.cli("submit", r.file("failure.toml", `name="failure"
[requires]
ram="64 MiB"
[commands]
start="id -u >outputs/before; exit 12"
on_failure='test "$(id -u)" = "$(cat outputs/before)" && echo failed >outputs/hook'
`)))[0]
	released := func(id string) *control.Job {
		st := r.wait("v", func(st api.Status) bool {
			j := st.Jobs[id]
			return j != nil && j.Result != "" && j.Latest() != nil && j.Latest().Released && j.Allocation == nil
		})
		return st.Jobs[id]
	}
	if j := released(failure); j.Result != control.Failed {
		t.Fatalf("expected job failure, got %s", j.Result)
	}
	hook, e := os.ReadFile(node + "/work/outputs/" + failure + "/hook")
	must(e)
	if string(hook) != "failed\n" {
		t.Fatalf("on_failure result %q", hook)
	}
	t.Log("on_failure ran under the job identity")
	killed := strings.Fields(r.cli("submit", "--name", "kill-tree", "--ram", "64MiB", "--", `setsid /bin/sh -c 'echo $$ >outputs/grandchild; exec sleep 40' & wait`))[0]
	var pid int
	r.wait("v", func(st api.Status) bool {
		b, _ := os.ReadFile(node + "/work/outputs/" + killed + "/grandchild")
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 1 && st.Jobs[killed].Status() == "running"
	})
	child, err := unix.PidfdOpen(pid, 0)
	must(err)
	defer unix.Close(child)
	r.cli("kill", killed)
	released(killed)
	if n, err := unix.Poll([]unix.PollFd{{Fd: int32(child), Events: unix.POLLIN}}, 0); err != nil || n != 1 {
		t.Fatalf("descendant still alive at release: %d %v", n, err)
	}
	t.Log("explicit kill reaped detached descendant before release")

	register := func(name string, mode os.FileMode) {
		src := inbox + "/" + name
		must(os.Mkdir(src, 0700))
		must(os.Chown(src, -1, 45120))
		must(os.Chmod(src, mode))
		must(os.WriteFile(src+"/value", []byte(name), 0600))
		must(os.Chown(src+"/value", -1, 45120))
		// The fixture owner is responsible for permissions on external links.
		must(os.Chmod(src+"/value", 0640))
		m, e := packages.Scan(src)
		must(e)
		d, _, e := m.Identify()
		must(e)
		r.cli("package", "link", src, name+"@1.0.0", "--node", "w", "--expected-digest", d)
	}
	register("left", 0750)
	register("right", 0750)
	var pair []string
	for _, names := range [][2]string{{"left", "right"}, {"right", "left"}} {
		f := r.file(names[0]+".toml", fmt.Sprintf(`name="%[1]s"
[requires]
ram="64 MiB"
[requires.package]
data={name="%[1]s",version="1.0.0"}
[commands]
start="""
set -eu
cd "$GDAC_INPUTS/data"
test "$(cat value)" = %[1]s
test -f ../%[2]s/value
if (echo bad >> value) 2>/dev/null; then exit 7; fi
test "$(cat ../%[2]s/value)" = %[2]s
/bin/sh -ec 'test "$(cat value)" = %[1]s; test "$(cat ../%[2]s/value)" = %[2]s; id -u > "$GDAC_OUTPUTS/prefix"'
"""
`, names[0], names[1]))
		pair = append(pair, strings.Fields(r.cli("submit", f))[0])
	}
	done(pair[0])
	done(pair[1])
	if len(prefix(pair[0])) != 1 || len(prefix(pair[1])) != 1 || prefix(pair[0])[0] == prefix(pair[1])[0] {
		t.Fatal("reused UID")
	}
	for _, name := range []string{"left", "right"} {
		r.cli("package", "verify", name+"@1.0.0", "--node", "w")
		fi, e := os.Stat(inbox + "/" + name + "/value")
		must(e)
		if fi.Mode().Perm() != 0640 {
			t.Fatal("changed external mode")
		}
	}
	t.Log("both identities can read group-readable siblings, and neither can change them")
	rejected := func(id, reason string) {
		t.Helper()
		r.wait("v", func(st api.Status) bool {
			j := st.Jobs[id]
			if j == nil {
				return false
			}
			if j.Started || j.Latest() != nil || j.Allocation != nil {
				t.Fatal("invalid job reached dispatch", id)
			}
			return strings.Contains(st.Fleet["w"].Prepared[id].Problem+j.Problem+j.Rejected["w"], reason)
		})
		r.cli("cancel", id)
	}
	register("inaccessible", 0700)
	blocked := strings.Fields(r.cli("submit", r.file("blocked.toml", `name="mapping"
[requires]
ram="64 MiB"
[requires.package]
data={name="inaccessible",version="1.0.0"}
[commands]
start="exit 67"
`)))[0]
	rejected(blocked, "cannot map")
	info, err := os.Stat(inbox + "/inaccessible")
	must(err)
	if info.Mode().Perm() != 0700 {
		t.Fatal("changed inaccessible directory")
	}
	r.cli("package", "verify", "inaccessible@1.0.0", "--node", "w")
	gpu := strings.Fields(r.cli("submit", "--name", "virtual-gpu", "--ram", "64MiB", "--vram", "32MiB", "--", `test "$CUDA_VISIBLE_DEVICES" = virtual-0`))[0]
	done(gpu)
	t.Log("inaccessible input rejected before dispatch and virtual GPU assignment visible")
	testWatcherLoss(t, r, node, false)
}

func testWatcherLoss(t *testing.T, r *rig, node string, gpu bool) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Lose only a watcher created by this fixture. Never signal an
	// unverified PID. The bounded shell writes one marker then exits.
	args := []string{"submit", "--name", "lost-evidence", "--ram", "64MiB"}
	if gpu {
		args = append(args, "--exclusive", "--vram", "64MiB")
	}
	uncertain := strings.Fields(r.cli(append(args, "--", "echo once >>outputs/count; sleep 3; touch outputs/finished")...))[0]
	out := node + "/work/outputs/" + uncertain + "/"
	active := r.wait("v", func(st api.Status) bool {
		_, err := os.Stat(out + "count")
		return err == nil && st.Jobs[uncertain].Status() == "running"
	})
	command := active.Jobs[uncertain].Latest().Main.ID
	dir := node + "/work/commands/" + command
	var record runtime.Status
	must(local.Read(dir+"/status", &record))
	if record.ID != command || record.WatcherPID < 2 || !record.Started || record.Done {
		t.Fatal("no live watcher")
	}
	watcher, err := unix.PidfdOpen(record.WatcherPID, 0)
	must(err)
	defer unix.Close(watcher)
	argv, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", record.WatcherPID))
	must(err)
	if !strings.HasSuffix(string(argv), "\x00__watch\x00"+dir+"\x00") {
		t.Fatal("unexpected test watcher")
	}
	must(unix.PidfdSendSignal(watcher, unix.SIGKILL, nil, 0))
	unknown := func(st api.Status) bool {
		j := st.Jobs[uncertain]
		if len(j.Attempts) != 1 || j.Result != "" || j.Allocation == nil || j.Latest().Released {
			t.Fatal("lost reservation after watcher failure")
		}
		return j.Status() == "unknown"
	}
	r.wait("v", unknown)
	r.stop("w")
	r.start("w")
	r.wait("v", func(st api.Status) bool {
		_, err := os.Stat(out + "finished")
		return unknown(st) && err == nil && st.Health["w"].Readiness == "ready"
	})
	count, err := os.ReadFile(out + "count")
	must(err)
	if string(count) != "once\n" {
		t.Fatal("command replay after watcher loss")
	}
	t.Log("watcher loss retained unknown and the allocation after Worker restart")
}

// The guest init may drop capabilities on just one OS thread. Verify the
// child that will start the controller, not the parent's intent. This flag
// only asserts fixture conditions and cannot choose a runtime backend.
func assertLabCapabilities(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"CapBnd", "CapEff"} {
		_, line, ok := strings.Cut(string(raw), "\n"+name+":")
		if !ok {
			t.Fatal("missing", name)
		}
		line, _, _ = strings.Cut(line, "\n")
		bits, err := strconv.ParseUint(strings.TrimSpace(line), 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		admin := bits&(1<<unix.CAP_SYS_ADMIN) != 0
		t.Logf("test child %s=%016x CAP_SYS_ADMIN=%t", name, bits, admin)
		if admin {
			t.Fatalf("unexpected CAP_SYS_ADMIN in %s", name)
		}
	}
}

// The disposable guest has a conflict at UID 52200 and an occupied GID
// 52201. A pool conflict must not prevent a managed copy from arriving.
func testUnixStorageT92b(t *testing.T) {
	node, src := t.TempDir(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Chmod(node, 0700))
	must(os.WriteFile(filepath.Join(node, "config.json"), []byte("{}"), 0600))
	must(os.WriteFile(filepath.Join(src, "data"), []byte("sample"), 0600))
	m, err := packages.Scan(src)
	must(err)
	digest, _, err := m.Identify()
	must(err)
	b := runtime.Backend{Root: filepath.Join(node, "work"), AllowUnsandboxed: true,
		UnixFirst: 52200, UnixLast: 52200, UnixReadGID: 45120}
	store := packages.Store{Root: filepath.Join(node, "packages")}
	// Stop after permissions have been applied, before the atomic rename.
	store.PrepareObject = func(dir string) error {
		must(b.PrepareObject(dir))
		var st unix.Stat_t
		must(unix.Lstat(filepath.Join(dir, "data"), &st))
		if st.Gid != b.UnixReadGID || st.Mode&0777 != 0640 {
			t.Fatalf("safe group was not granted read access: gid=%d mode=%o", st.Gid, st.Mode)
		}
		return os.ErrClosed
	}
	if err := store.Import(src, m, digest); err != os.ErrClosed {
		t.Fatalf("expected interrupted install, got %v", err)
	}
	// On retry the read group itself is unsafe. Finish the install privately.
	b.UnixReadGID = 52201
	store.PrepareObject = b.PrepareObject
	must(store.Import(src, m, digest))
	must(packages.Verify(store.Path(digest), digest))
	for _, path := range []string{store.Path(digest), filepath.Join(store.Path(digest), "data"), filepath.Join(src, "data")} {
		var st unix.Stat_t
		must(unix.Lstat(path, &st))
		if st.Uid != 0 || st.Mode&0077 != 0 {
			t.Fatalf("expected a private path %s, got uid=%d mode=%o", path, st.Uid, st.Mode)
		}
	}
}

func unixRig(t *testing.T, physical bool) (*rig, string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatal("test controller requires provisioned credentials")
	}
	if os.Getenv("GDAC_UNIX_QEMU") == "1" {
		assertLabCapabilities(t)
	}
	exe, err := os.Executable()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	root, err := os.MkdirTemp("/tmp", "gdac-worker-lab-")
	must(err)
	r := &rig{dir: root, t: t, procs: map[string]*exec.Cmd{}}
	t.Cleanup(func() {
		for id := range r.procs {
			r.stop(id)
		}
		if t.Failed() {
			for _, id := range []string{"v", "w"} {
				data, _ := os.ReadFile(root + "/" + id + ".log")
				t.Log(string(data[max(0, len(data)-1600):]))
			}
		}
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	for _, name := range []string{"gdac", "gdacd"} {
		must(os.Symlink(filepath.Join(filepath.Dir(exe), name), filepath.Join(root, name)))
	}
	p := ports(t, 2)
	nodes := []config.Machine{
		{ID: "v", Role: "voter", Host: "127.0.0.1", Port: p[0]},
		{ID: "w", Role: "worker", Host: "127.0.0.1", Port: p[1], Virtual: true, Hardware: scheduler.Node{
			RAM: domain.GiB, Concurrent: true, MaxCPUOnlyJobs: new(2), GPUs: []domain.GPU{{UUID: "virtual-0", Name: "none", VRAM: domain.GiB}},
		}},
	}
	if physical {
		nodes[1].Virtual = false
		nodes[1].Hardware = scheduler.Node{}
	}
	topology, err := json.Marshal(nodes)
	must(err)
	dep := root + "/deployment"
	r.cli("init", "--dir", dep, "--topology", r.file("machines.json", string(topology)))
	r.client, err = api.Open(dep + "/client")
	must(err)
	node := dep + "/nodes/w"
	inbox := node + "/inbox"
	must(os.MkdirAll(inbox+"/sample", 0700))
	// The synthetic GPU VM starts with the UID defaults and a single local
	// opt-in. The other fixtures reserve a smaller custom range.
	defaults := physical && os.Getenv("GDAC_UNIX_QEMU") == "1"
	readGID := 45120
	if defaults {
		readGID = 44999
	}
	for _, d := range []string{root, dep, dep + "/nodes", inbox, inbox + "/sample"} {
		must(os.Chown(d, -1, readGID))
		must(os.Chmod(d, 0710))
	}
	must(os.Chmod(inbox+"/sample", 0750))
	for path, value := range map[string]string{"sample/value": "linked\n", "other": "undeclared\n"} {
		f := inbox + "/" + path
		must(os.WriteFile(f, []byte(value), 0600))
		must(os.Chown(f, -1, readGID))
		must(os.Chmod(f, 0640))
	}
	// Legacy policy files (even one with matching node and identities)
	// are not a grant to change from a sandbox to Unix permissions.
	legacy := node + "/runtime-native.json"
	must(os.WriteFile(legacy, []byte(`{"version":1,"node":"w","allow_unix":true,"ipc":"private-sockets","pool":{"first_uid":45101,"last_uid":45116,"read_gid":45120}}`), 0600))
	checkRuntime(t, r, node, "unavailable")
	must(os.Remove(legacy))
	checkRuntime(t, r, node, "unavailable")
	if !defaults {
		var cfg config.Node
		must(local.Read(node+"/config.json", &cfg))
		cfg.UnixFirst, cfg.UnixLast, cfg.UnixReadGID = 45101, 45116, uint32(readGID)
		must(local.Write(node+"/config.json", cfg))
	}
	r.cli("node", "allow-unsandboxed", "on", "--dir", node)
	checkRuntime(t, r, node, "available")
	if defaults {
		r.cli("node", "allow-unsandboxed", "off", "--dir", node)
		checkRuntime(t, r, node, "unavailable")
		r.cli("node", "allow-unsandboxed", "on", "--dir", node)
	}
	t.Setenv("GDAC_CONTROLLER_SENTINEL", "fixture")
	t.Setenv("SSH_AUTH_SOCK", root+"/synthetic-agent.sock")
	r.start("v")
	r.start("w")
	st := r.wait("v", func(s api.Status) bool { return s.Health["w"].Readiness == "ready" && s.Fleet["w"].StorageOps })
	if native := st.Fleet["w"].Runtimes["native"]; native.Status != "available" || native.Backend != "unix" {
		t.Fatal("worker startup probe", native)
	}
	checkRuntime(t, r, node, "available")
	return r, node
}

func checkRuntime(t *testing.T, r *rig, node, want string) {
	t.Helper()
	var report struct {
		Node     string
		Runtimes map[string]control.RuntimeStatus
	}
	out := r.cli("--json", "runtime", "check", "native", "--dir", node)
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err, out)
	}
	native := report.Runtimes["native"]
	if report.Node != "w" || native.Status != want || want == "available" && native.Backend != "unix" || want == "unavailable" && native.Reason == "" {
		t.Fatalf("wanted %s Native, got %s", want, out)
	}
}
