package integration

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/local"
	"gdac/internal/runtime"
)

func scratchGone(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func scratchText(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("%s: %q %v", path, data, err)
	}
}

func TestScratchLifecycleT89(t *testing.T) {
	r := newRig(t, 1)
	worker := r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool {
		return s.Health["rent"].Readiness == "ready" && s.Health["n0"].Readiness == "ready"
	})
	for _, node := range []string{"n0", "rent"} {
		work := r.dir + "/deployment/nodes/n0/work"
		if node == "rent" {
			work = worker + "/work"
		}
		r.cli("node", "auto-gc", node, "off")
		for _, outcome := range []control.Outcome{control.Succeeded, control.Failed, control.Cancelled} {
			name := node + "-" + string(outcome)
			const loop = "for i in $(seq 900); do test -f tmp/stop && exit 0; sleep 0.05; done; exit 2"
			const prefix = "echo started; mkdir -p tmp/home; echo keep > tmp/home/value; "
			ref := node + "@1.0.0"
			var commands string
			switch outcome {
			case control.Succeeded:
				commands = fmt.Sprintf("start=%q\nfinalize=%q\n[publish]\n%q='product'", prefix+"true", "mkdir outputs/product; cp tmp/home/value outputs/product/value", ref)
			case control.Failed:
				commands = fmt.Sprintf("start=%q\non_failure=%q", prefix+"exit 3", "cp tmp/home/value outputs/evidence")
			case control.Cancelled:
				commands = fmt.Sprintf("start=%q\ninterrupt=%q\nresume='exit 9'", prefix+loop, "test -f outputs/allow || exit 8; cp tmp/home/value outputs/evidence && touch tmp/stop")
			}
			spec := r.file(name+".toml", fmt.Sprintf("name=%q\n[requires]\nram='1 GiB'\n[requires.node]\nid=%q\n[commands]\n%s\n", name, node, commands))
			id := strings.Fields(r.cli("submit", spec))[0]
			session := work + "/sessions/" + id + "-a1"
			output := work + "/outputs/" + id
			if outcome == control.Cancelled {
				r.wait("n0", func(st api.Status) bool {
					return st.Jobs[id].Status() == "running" && !scratchGone(session+"/tmp/home/value")
				})
				r.cli("cancel", id)
				r.wait("n0", func(st api.Status) bool { return st.Jobs[id].StopFailed() })
				scratchText(t, session+"/tmp/home/value", "keep\n")
				if err := os.WriteFile(output+"/allow", nil, 0600); err != nil {
					t.Fatal(err)
				}
				r.cli("retry-cancel", id)
			}
			st := r.wait("n0", func(st api.Status) bool {
				j := st.Jobs[id]
				return j.Result != "" && j.Latest().Released && scratchGone(session+"/tmp") && (outcome != control.Succeeded || j.Publications[ref].Status == control.Published)
			})
			j := st.Jobs[id]
			if j.Result != outcome || len(j.Attempts) != 1 || !j.Latest().AllDone() {
				t.Fatal(j)
			}
			for _, path := range []string{session + "/session", work + "/commands/" + id + "-a1-start/status", work + "/instances/" + j.Latest().Instance + "/instance"} {
				if _, err := os.Stat(path); err != nil {
					t.Fatal(err)
				}
			}
			if got := r.cli("logs", id); !strings.Contains(got, "started") {
				t.Fatal(name, got)
			}
			if outcome == control.Succeeded {
				dest := r.dir + "/export-" + node
				r.cli("package", "export", ref, dest, "--node", node)
				scratchText(t, dest+"/value", "keep\n")
				r.cli("job", "export", id, dest+"-job", "--path", "product")
				scratchText(t, dest+"-job/value", "keep\n")
			} else {
				scratchText(t, output+"/evidence", "keep\n")
			}
		}
	}
}

func TestScratchResumeRestartT89aT89b(t *testing.T) {
	r := newRig(t, 1)
	dir := r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(st api.Status) bool { return st.Health["rent"].Readiness == "ready" })
	r.cli("node", "auto-gc", "rent", "off")
	r.cli("node", "instance-retention", "rent", "30d")
	file := r.file("pause.toml", `name="pause"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[commands]
start="echo old >tmp/state; for i in $(seq 1200); do test -f tmp/stop && exit 0; sleep 0.05; done; exit 6"
interrupt="cp tmp/state outputs/checkpoint && touch tmp/stop"
resume="test ! -e tmp/state || exit 7; echo new >tmp/state; echo resumed >>outputs/count; for i in $(seq 1200); do test -f outputs/done && exit 0; sleep 0.05; done; exit 8"
`)
	id := strings.Fields(r.cli("submit", file))[0]
	work := dir + "/work"
	session := work + "/sessions/" + id
	old, newer := session+"-a1", session+"-a2"
	outputs := work + "/outputs/" + id
	st := r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Status() == "running" && !scratchGone(old+"/tmp/state") })
	instance := st.Jobs[id].Instance
	r.cli("node", "gc", "rent", "--pin", instance)
	// Occupy the private retirement name. Recovery must not remove that
	// unrelated entry or block the next assignment.
	obstruction := old + "/.retired-tmp"
	if err := os.WriteFile(obstruction, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	r.cli("pause", id)
	r.wait("n0", func(s api.Status) bool {
		j := s.Jobs[id]
		log, _ := os.ReadFile(r.dir + "/rent.log")
		return j.Status() == "paused" && j.Latest().Released && strings.Contains(string(log), "attempt "+id+"-a1:")
	})
	scratchText(t, obstruction, "unrelated")
	r.cli("resume", id)
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Status() == "running" && !scratchGone(newer+"/tmp/state") })
	scratchText(t, old+"/tmp/state", "old\n")
	r.stop("rent")
	r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Presence == "offline" })
	if err := os.Remove(obstruction); err != nil {
		t.Fatal(err)
	}
	r.startDir("rent", dir)
	r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Readiness == "ready" && scratchGone(old+"/tmp") })
	scratchText(t, newer+"/tmp/state", "new\n")
	scratchText(t, outputs+"/checkpoint", "old\n")
	if err := os.WriteFile(outputs+"/done", nil, 0600); err != nil {
		t.Fatal(err)
	}
	st = r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Result != "" && scratchGone(newer+"/tmp") })
	if j := st.Jobs[id]; len(j.Attempts) != 2 || j.Result != control.Succeeded || j.Instance != instance {
		t.Fatal(j)
	}
	scratchText(t, outputs+"/count", "resumed\n")
	if _, err := os.Stat(work + "/instances/" + instance + "/pinned"); err != nil {
		t.Fatal(err)
	}
}

func TestScratchOfflineHookT89b(t *testing.T) {
	r := newRig(t, 1)
	dir := r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Readiness == "ready" })
	spec := r.file("offline.toml", `name="offline"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[commands]
start="echo pending >tmp/value; for i in $(seq 900); do test -f outputs/exit && exit 0; sleep 0.05; done; exit 7"
finalize="cat tmp/value >>outputs/receipt"
`)
	id := strings.Fields(r.cli("submit", spec))[0]
	outputs := dir + "/work/outputs/" + id
	tmp := dir + "/work/sessions/" + id + "-a1/tmp"
	r.wait("n0", func(st api.Status) bool { return st.Jobs[id].Status() == "running" && !scratchGone(tmp+"/value") })
	r.stop("n0")
	if err := os.WriteFile(outputs+"/exit", nil, 0600); err != nil {
		t.Fatal(err)
	}
	// Observe the local exit record with the only voter offline. Wait
	// through a failed poll after exit before allowing authorization.
	deadline := time.Now().Add(12 * time.Second)
	var status runtime.Status
	for !status.Done {
		if time.Now().After(deadline) {
			t.Fatal("main did not finish offline")
		}
		time.Sleep(50 * time.Millisecond)
		if err := local.Read(dir+"/work/commands/"+id+"-a1-start/status", &status); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(r.dir + "/rent.log")
	if err != nil {
		t.Fatal(err)
	}
	for {
		log, err := os.Stat(r.dir + "/rent.log")
		if err != nil {
			t.Fatal(err)
		}
		if log.Size() > info.Size() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected failed poll")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !scratchGone(outputs + "/receipt") {
		t.Fatal("finalize ran before authorization")
	}
	scratchText(t, tmp+"/value", "pending\n")
	r.start("n0")
	r.wait("n0", func(st api.Status) bool {
		j := st.Jobs[id]
		return j != nil && j.Result == control.Succeeded && j.Latest().Released && scratchGone(tmp)
	})
	scratchText(t, outputs+"/receipt", "pending\n")
}
