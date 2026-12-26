package main

import (
	"strings"
	"testing"

	"gdac/internal/control"
	"gdac/internal/domain"
)

func actionFixture() dashboard {
	d := dashboardFixture()
	j := d.view.Jobs["a"]
	j.Spec.Commands = domain.Commands{Start: "test", Interrupt: "stop", Resume: "continue"}
	j.Latest().Main.ID = "a-start"
	d.frame(96, 24)
	d.input('\r')
	return d
}

func typeKeys(d *dashboard, text string) *control.Action {
	var a *control.Action
	for _, k := range text {
		a, _ = d.input(k)
	}
	return a
}

func TestActionMenuPolicy(t *testing.T) {
	d := actionFixture()
	if d.menu == nil || d.menu.id != "a" {
		t.Fatal("missing menu")
	}
	d.selected = "b" // Simulate a moving list while the menu is open.
	state, _ := control.Decode(nil)
	state.Jobs = d.view.Jobs
	apply := func(keys string) {
		t.Helper()
		a := typeKeys(&d, keys)
		if a == nil || a.Job != "a" || a.RequestID == "" {
			t.Fatalf("wrong request for %q: %+v", keys, a)
		}
		if _, err := state.Apply(*a); err != nil {
			t.Fatal(err)
		}
	}
	j := state.Jobs["a"]
	for _, v := range []string{"max", "-42", "0", "min"} {
		apply("+" + v + "\r")
		if priority(j.Priority) != v {
			t.Fatal(j.Priority)
		}
	}
	apply("j\r")
	if domain.Enabled(j.Spec.CanPreempt) {
		t.Fatal("still allowed to preempt")
	}
	apply("j\r")
	if domain.Enabled(j.Spec.Preemptible) {
		t.Fatal("not protected")
	}
	apply("p")
	if j.Intent != control.Pause {
		t.Fatal(j.Intent)
	}
	apply("r")
	if j.Intent != control.Run {
		t.Fatal(j.Intent)
	}
	d.menu.selected = renameJob
	apply("\r新训练\r")
	if j.Spec.Name != "新训练" {
		t.Fatal(j.Spec.Name)
	}
	j.Rejected = map[string]string{"box": "not ready"}
	d.menu.selected = retryPrep
	apply("\r")
	if len(j.Rejected) != 0 {
		t.Fatal("retry failed")
	}
}

func TestActionMenuGuards(t *testing.T) {
	d := actionFixture()
	j := d.view.Jobs["a"]
	for _, k := range []actionKey{resumeJob, retryPrep, retryCancel} {
		d.menu.selected = k
		if a := typeKeys(&d, "\r"); a != nil || d.menu.err == "" || d.menu.editing {
			t.Fatalf("enabled %d", k)
		}
	}
	d.menu.selected = forceStop
	if a := typeKeys(&d, "\ryes\r"); a != nil || !d.menu.editing {
		t.Fatal("yes must not force stop")
	}
	typeKeys(&d, "\x1b\rkill")
	j.Latest().ID = "new-attempt"
	if a := typeKeys(&d, "\r"); a != nil || d.menu.editing {
		t.Fatal("attempt changed")
	}
	if a := typeKeys(&d, "\rkill\r"); a == nil || a.Kind != "kill" {
		t.Fatal(a)
	}
	if a := typeKeys(&d, "cyes\r"); a == nil || a.Kind != "cancel" {
		t.Fatal(a)
	}
	j.Intent = control.Cancel
	j.Latest().StopFailed = true
	j.Latest().Stops = []*control.Command{{Reason: "cancel", Phase: control.Exited, Code: 1}}
	d.menu.selected = retryCancel
	if a := typeKeys(&d, "\ryes\r"); a == nil || a.Kind != "retry-cancel" {
		t.Fatal(a)
	}
	j.Spec.Commands = domain.Commands{Start: "test"}
	if d.disabled(j, editYield) == "" {
		t.Fatal("no interrupt or resume")
	}
	typeKeys(&d, "+500")
	d.offline = "offline"
	if a := typeKeys(&d, "\r"); a != nil {
		t.Fatal("submitted offline")
	}
	d.offline = ""
	delete(d.view.Jobs, "a")
	if a := typeKeys(&d, "+123\r"); a != nil {
		t.Fatal("retargeted missing job")
	}
	checkedRows(t, &d, 38, 24)
}

func TestActionMenuLayoutsAndLogs(t *testing.T) {
	d := actionFixture()
	j := d.view.Jobs["a"]
	j.Spec.Name = "训练📙\x1b[2J" + strings.Repeat("任务", 55)
	for _, width := range []int{24, 28, 38, 49, 51, 66, 69, 70, 78, 96, 120} {
		for _, h := range []int{12, 18, 24, 34} {
			for _, color := range []bool{false, true} {
				d.color = color
				for i := range jobOptions {
					d.menu.selected = actionKey(i)
					checkedRows(t, &d, width, h)
				}
				d.menu.selected = renameJob
				typeKeys(&d, "\r"+strings.Repeat("猫📙", 36))
				if !strings.Contains(strings.Join(checkedRows(t, &d, width, h), ""), "▏") {
					t.Fatal("missing input cursor")
				}
				d.input(27)
			}
		}
	}
	j.Result = control.Succeeded
	j.Latest().Finalize = &control.Command{ID: "final", Kind: "finalize", Phase: control.Exited}
	typeKeys(&d, "\x1b\r\r")
	v := d.currentLog()
	if v == nil || v.commands[v.index].id != "a-start" {
		t.Fatal("expected latest main command")
	}
	v.data = []byte("hello\x1b[2J\n" + strings.Repeat("进度 42\n", 35) + "last")
	d.input(keyEnd)
	if !strings.Contains(strings.Join(checkedRows(t, &d, 24, 12), ""), "last") {
		t.Fatal("cannot scroll logs")
	}
	d.input(keyRight)
	v = d.currentLog()
	if v.commands[v.index].id != "final" || !v.pending {
		t.Fatal("missing hook log")
	}
	v.data = make([]byte, logChunk)
	d.input(']')
	if d.currentLog().offset != logChunk {
		t.Fatal("next chunk")
	}
	d.input('[')
	if d.currentLog().offset != 0 {
		t.Fatal("previous chunk")
	}
	d.input(27)
	if d.currentLog() != nil || d.menu == nil {
		t.Fatal("escape from logs")
	}
}
