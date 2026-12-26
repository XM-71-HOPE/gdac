package executor

import (
	"errors"
	"os"
	"testing"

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
