package executor

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
)

func TestNeverUseStaleGrantT02T66T67(t *testing.T) {
	for _, kind := range []string{"not-received", "late-cancel", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			b := runtime.Backend{Root: t.TempDir(), Node: "n"}
			e := Executor{Backend: b, Session: "new"}
			j := &control.Job{ID: "j", Intent: control.Run, Spec: domain.Spec{Commands: domain.Commands{Start: "exit 42"}}, Allocation: &scheduler.Allocation{}}
			a := &control.Attempt{ID: "a", Node: "n", Main: control.Command{ID: "main", Kind: "start", Phase: control.Granted, Owner: "old"}}
			j.Attempts = []*control.Attempt{a}
			st := &control.State{Jobs: map[string]*control.Job{"j": j}}
			switch kind {
			case "late-cancel":
				a.Main.Owner = "new"
				j.Intent = control.Cancel
			case "unknown":
				a.Main.Phase = control.Running
				j.Started = true
			}
			if err := e.Step(st); err != nil {
				t.Fatal(err)
			}
			v, err := b.InspectCommand("main")
			if kind == "unknown" {
				if !errors.Is(err, os.ErrNotExist) || a.Uncertain == "" || a.Released || j.Result != "" {
					t.Fatal("lost evidence cannot release", v, err)
				}
				return
			}
			if err != nil || v.Started || !v.Done || a.Main.Phase != control.Sealed || !a.Released {
				t.Fatal(v, err, a)
			}
			if kind == "late-cancel" && j.Result != control.Cancelled {
				t.Fatal(j.Result)
			}
		})
	}
}

func TestMain(m *testing.M) { runtime.HandleHelper(); os.Exit(m.Run()) }

func TestReceivedStartGrantWorksOfflineOnceT67(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Linux namespaces")
	}
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("requires bwrap")
	}
	b := runtime.Backend{Root: t.TempDir(), Node: "n"}
	if err := b.PrepareInstance(t.Context(), runtime.Instance{ID: "i", Job: "j"}); err != nil {
		t.Fatal(err)
	}
	e := Executor{Backend: b, Session: "original", Inputs: func(*control.Job) (map[string]string, error) { return nil, nil }}
	a := &control.Attempt{Node: "n", ID: "a", Instance: "i", Main: control.Command{ID: "main", Kind: "start", Phase: control.Granted, Owner: "original"}}
	j := &control.Job{ID: "j", Instance: "i", Intent: control.Run, Attempts: []*control.Attempt{a}, Spec: domain.Spec{Commands: domain.Commands{Start: "echo once >> outputs/count", Finalize: "echo unauthorized > outputs/finish"}}}
	s := &control.State{Jobs: map[string]*control.Job{"j": j}}
	// Two deliveries of the same previously granted snapshot, without
	// consulting a live leader. No grant exists for the finalize command.
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var snapshot control.State
		if err := json.Unmarshal(data, &snapshot); err != nil {
			t.Fatal(err)
		}
		if err := e.Step(&snapshot); err != nil {
			t.Fatal(err)
		}
	}
	end := time.Now().Add(10 * time.Second)
	for !a.Main.Done() && time.Now().Before(end) {
		if err := e.Step(s); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if a.Finalize == nil || a.Main.Phase != control.Exited {
		t.Fatal(a)
	}
	if err := e.Step(s); err != nil {
		t.Fatal(err)
	}
	count, err := os.ReadFile(b.Root + "/outputs/j/count")
	if err != nil || string(count) != "once\n" || a.Finalize.Phase != control.Ready || j.Result != "" || a.Released {
		t.Fatal(string(count), err, a)
	}
	if _, err := os.Stat(b.Root + "/outputs/j/finish"); !os.IsNotExist(err) {
		t.Fatal("unapproved finalize")
	}
}
