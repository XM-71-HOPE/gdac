package main

import (
	"bytes"
	"gdac/internal/control"
	"strings"
	"testing"
)

func TestInterruptWaitDetailsT86(t *testing.T) {
	d := dashboardFixture()
	j := d.view.Jobs["a"]
	a := j.Latest()
	stop := &control.Command{Kind: "interrupt", Reason: "preempt", Phase: control.Planned}
	a.Stops = []*control.Command{stop}
	check := func(want string) {
		t.Helper()
		var buf bytes.Buffer
		(&report{Writer: &buf, width: 108}).job(d.view, j)
		sheet := detailSheet{d: &d, width: 72}
		sheet.job(j)
		if !strings.Contains(buf.String(), want) || !strings.Contains(strings.Join(sheet.lines, "\n"), want) {
			t.Fatalf("missing %q in CLI or TUI\n%s\n%v", want, buf.String(), sheet.lines)
		}
	}
	check("waiting for interrupt preflight")
	stop.Phase = control.Ready
	check("waiting for interrupt authorization")
	stop.Phase = control.Granted
	check("waiting for interrupt start confirmation")
	stop.Phase = control.Running
	check("waiting for interrupt script")
	stop.Phase = control.Exited
	check("waiting for main command to exit")
	a.Main.Phase = control.Exited
	check("waiting for resource verification")
	a.Uncertain = "unconfirmed command"
	check(a.Uncertain)
	a.Uncertain = ""
	delete(d.view.Health, "box")
	delete(d.view.Fleet, "box")
	if _, state, reason := jobLine(d.view, j); state != "unknown" || reason != "node offline" {
		t.Fatal(state, reason)
	}
}
