package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gdac/internal/domain"
)

func TestMain(m *testing.M) { HandleHelper(); os.Exit(m.Run()) }

func waitStatus(t *testing.T, b Backend, id string, done bool) Status {
	t.Helper()
	end := time.Now().Add(15 * time.Second)
	for time.Now().Before(end) {
		status, err := b.InspectCommand(id)
		if err != nil {
			t.Fatal(err)
		}
		if status.Done || (!done && status.Started) {
			return status
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, _, _ := b.LogsForCommand(id, 0)
	status, _ := b.InspectCommand(id)
	t.Fatalf("timeout waiting for %s: %+v, log: %s", id, status, data)
	return Status{}
}

func startSession(t *testing.T) (Backend, Session) {
	t.Helper()
	if testing.Short() {
		t.Skip("requires Linux namespaces")
	}
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bubblewrap unavailable")
	}
	b := Backend{Root: t.TempDir(), Node: "test"}
	p := t.TempDir()
	if err := os.WriteFile(filepath.Join(p, "asset"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	i := Instance{ID: "i1", Job: "job", Env: domain.Environment{Runtime: "native"}, Inputs: map[string]string{"data": p}}
	if err := b.PrepareInstance(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	s, err := b.OpenSession("job", "a1", "i1", "native", map[string]string{"data": p}, []string{"gpu1", "gpu2"})
	if err != nil {
		t.Fatal(err)
	}
	return b, s
}

func TestDurableCommandT02T04(t *testing.T) {
	b, s := startSession(t)
	c := Command{ID: "main", Session: s, Script: `
set -eu
test "$GDAC_JOB_DIR" = "$PWD"
test "$CUDA_VISIBLE_DEVICES" = "gpu1,gpu2"
test -z "${GDAC_INTERRUPT_REASON:-}"
if (echo changed > inputs/data/asset) 2>/dev/null; then exit 42; fi
cat inputs/data/asset
echo hello >>outputs/count
(sleep 0.4; echo complete >outputs/child) &
exit 0`}
	if err := b.ExecCommand(c); err != nil {
		t.Fatal(err)
	}
	if err := b.ExecCommand(c); err != nil {
		t.Fatal(err)
	}
	reborn := Backend{Root: b.Root, Node: b.Node}
	v := waitStatus(t, reborn, "main", true)
	data, _, _ := b.LogsForCommand("main", 0)
	// Instrumented copies of the test binary warn on exit because the
	// isolated watchers intentionally do not inherit a host GOCOVERDIR.
	log := string(data)
	if testing.CoverMode() != "" {
		log = strings.ReplaceAll(log, "warning: GOCOVERDIR not set, no coverage data emitted\n", "")
	}
	if v.Exit != 0 || !v.Started || log != "hello" {
		t.Fatalf("got %+v log %s", v, data)
	}
	for file, want := range map[string]string{"count": "hello\n", "child": "complete\n"} {
		p, err := os.ReadFile(filepath.Join(s.Outputs, file))
		if err != nil || string(p) != want {
			t.Fatal(file, string(p), err)
		}
	}
}

func TestInterruptAndKillT17(t *testing.T) {
	b, s := startSession(t)
	for _, reason := range []string{"pause", "kill"} {
		id := "main-" + reason
		c := Command{ID: id, Session: s, Script: fmt.Sprintf("for i in $(seq 200); do test -f tmp/%s && break; sleep 0.05; done", reason)}
		if err := b.ExecCommand(c); err != nil {
			t.Fatal(err)
		}
		if v := waitStatus(t, b, id, false); !v.Started || v.Done {
			data, _, _ := b.LogsForCommand(id, 0)
			t.Fatalf("%+v %s", v, data)
		}
		if reason == "pause" {
			stop := Command{ID: "interrupt", Reason: reason, Session: s, Script: `echo "$GDAC_INTERRUPT_REASON" >>outputs/stops; touch tmp/pause`}
			for range 2 {
				if err := b.ExecCommand(stop); err != nil {
					t.Fatal(err)
				}
			}
			if v := waitStatus(t, b, stop.ID, true); v.Exit != 0 || !v.Started {
				t.Fatal(v)
			}
			d, err := os.ReadFile(filepath.Join(s.Outputs, "stops"))
			if err != nil || string(d) != "pause\n" {
				t.Fatal(string(d), err)
			}
		} else if err := b.TerminateCommand(id); err != nil {
			t.Fatal(err)
		}
		v := waitStatus(t, b, id, true)
		if reason == "pause" && v.Exit != 0 || reason == "kill" && v.Exit != 137 {
			t.Fatal(v)
		}
	}
	if err := b.SealCommand("late", s.Attempt, "revoked"); err != nil {
		t.Fatal(err)
	}
	err := b.ExecCommand(Command{ID: "late", Session: s, Script: "exit 0"})
	if err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatal("late delivery after seal")
	}
}

func TestPrivateVenvAcrossAttempts(t *testing.T) {
	b, s := startSession(t)
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("uv unavailable")
	}
	i := Instance{ID: "venv1", Job: s.Job, Env: domain.Environment{Runtime: "venv"}}
	if err := b.PrepareInstance(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	for n, script := range []string{
		`python -c 'import sys,pathlib; pathlib.Path(sys.prefix,"user.change").touch()'; touch tmp/old; echo progress >outputs/step`,
		`set -e; test ! -e tmp/old; test -s outputs/step; python -c 'import sys,pathlib; assert pathlib.Path(sys.prefix,"user.change").exists()'`,
	} {
		if err := b.PrepareInstance(t.Context(), i); err != nil {
			t.Fatal(err)
		}
		session, err := b.OpenSession(i.Job, fmt.Sprintf("venv-a%d", n+1), i.ID, "venv", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		owner := trackTestScratch(t, b, session, i.ID)
		id := "command-" + session.Attempt
		if err := b.ExecCommand(Command{ID: id, Session: session, Script: script}); err != nil {
			t.Fatal(err)
		}
		v := waitStatus(t, b, id, true)
		if !v.Started || v.Exit != 0 {
			data, _, _ := b.LogsForCommand(id, 0)
			t.Fatalf("%+v %s", v, data)
		}
		checkScratchCleanup(t, b, session, owner)
	}
	if err := b.DestroyInstance(i.ID, i.Job); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Outputs, "step")); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointBoundariesT11(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("requires system python3")
	}
	var reference string
	run := func(t *testing.T, stage string) {
		b, s := startSession(t)
		data, err := filepath.Abs("testdata")
		if err != nil {
			t.Fatal(err)
		}
		s.Inputs = map[string]string{"code": data}
		script := "python3 inputs/code/train.py"
		if err := b.ExecCommand(Command{ID: "train", Session: s, Script: "STOP_AT=" + stage + " " + script}); err != nil {
			t.Fatal(err)
		}
		if stage != "baseline" {
			limit := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(s.Outputs, "ready")); err == nil {
					break
				}
				if time.Now().After(limit) {
					t.Fatal("did not reach boundary")
				}
				time.Sleep(20 * time.Millisecond)
			}
			if err := b.ExecCommand(Command{ID: "stop", Session: s, Reason: "preempt", Script: "touch tmp/stop"}); err != nil {
				t.Fatal(err)
			}
			if v := waitStatus(t, b, "stop", true); !v.Started || v.Exit != 0 {
				t.Fatal(v)
			}
		}
		if v := waitStatus(t, b, "train", true); !v.Started || v.Exit != 0 {
			log, _, _ := b.LogsForCommand("train", 0)
			t.Fatal(v, string(log))
		}
		if stage != "baseline" {
			if _, err := os.Stat(filepath.Join(s.Outputs, "finished")); !os.IsNotExist(err) {
				t.Fatal("training unexpectedly finished")
			}
			cp, err := os.ReadFile(filepath.Join(s.Outputs, "checkpoint.json"))
			if err != nil || !strings.HasPrefix(string(cp), map[string]string{"init": "[0,", "eval": "[60,", "checkpoint": "[100,"}[stage]) {
				t.Fatal(string(cp), err)
			}
			next, err := b.OpenSession(s.Job, "a2", "i1", "native", s.Inputs, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := b.ExecCommand(Command{ID: "resume", Session: next, Script: script}); err != nil {
				t.Fatal(err)
			}
			if v := waitStatus(t, b, "resume", true); !v.Started || v.Exit != 0 {
				t.Fatal(v)
			}
		}
		result, err := os.ReadFile(filepath.Join(s.Outputs, "finished"))
		if err != nil {
			t.Fatal(err)
		}
		if stage == "baseline" {
			reference = string(result)
		} else if string(result) != reference {
			t.Fatalf("resumed %s, expected %s", result, reference)
		}
	}
	run(t, "baseline")
	for _, stage := range []string{"init", "eval", "checkpoint"} {
		t.Run(stage, func(t *testing.T) { run(t, stage) })
	}
}

func TestConcurrentReadOnlyVenvT81(t *testing.T) {
	b, _ := startSession(t)
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("uv unavailable")
	}
	python, err := exec.Command("/usr/bin/python3", "-c", "import sys;print('%d.%d'%sys.version_info[:2])").Output()
	if err != nil {
		t.Skip("no system python")
	}
	minor := strings.TrimSpace(string(python))
	if _, err := os.Stat("/usr/bin/python" + minor); err != nil {
		t.Skip("missing versioned python")
	}
	env := domain.Environment{Runtime: "venv", Writable: new(false), Config: domain.EnvironmentConfig{Python: minor}}
	jobs := []Instance{{ID: "env-a", Job: "job-a", Env: env}, {ID: "env-b", Job: "job-b", Env: env}}
	results := make(chan error, len(jobs))
	for _, i := range jobs {
		go func() { results <- b.PrepareInstance(t.Context(), i) }()
	}
	for range jobs {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var base string
	for _, i := range jobs {
		inst, err := b.CheckInstance(i.ID, i.Job)
		if err != nil || inst.Base == "" || base != "" && base != inst.Base {
			t.Fatalf("base %s, got %+v: %v", base, inst, err)
		}
		base = inst.Base
		s, err := b.OpenSession(i.Job, i.Job+"-a1", i.ID, "venv", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		script := `set -eu
test -z "$CUDA_VISIBLE_DEVICES"
test ! -e outputs/value
if touch "$VIRTUAL_ENV/leak"; then exit 1; fi
python -c 'import sys; assert sys.version_info[:2] == tuple(map(int,"` + minor + `".split(".")))'
echo "$GDAC_JOB_ID" >outputs/value`
		owner := trackTestScratch(t, b, s, i.ID)
		id := "cmd-" + i.Job
		if err := b.ExecCommand(Command{ID: id, Session: s, Script: script}); err != nil {
			t.Fatal(err)
		}
		if v := waitStatus(t, b, id, true); !v.Started || v.Exit != 0 {
			data, _, _ := b.LogsForCommand(id, 0)
			t.Fatalf("%+v: %s", v, data)
		}
		checkScratchCleanup(t, b, s, owner)
		if err := b.DestroyInstance(i.ID, i.Job); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(s.Outputs, "value")); err != nil || string(data) != i.Job+"\n" {
			t.Fatal(string(data), err)
		}
	}
	if _, err := os.Stat(filepath.Join(b.Root, "bases", base)); !os.IsNotExist(err) {
		t.Fatal("unused base retained", err)
	}
}
