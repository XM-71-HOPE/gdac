package main

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestCommandArgs(t *testing.T) {
	for line, want := range map[string][]string{
		"  ":                                nil,
		"gdac":                              {"help"},
		`gdac --via box node labels box ""`: {"--via", "box", "node", "labels", "box", ""},
		`submit 'a b.toml' --name="new 训练"`: {"submit", "a b.toml", "--name=new 训练"},
		`fetch job folder\ name`:            {"fetch", "job", "folder name"},
		`rename a "literal \"quote\""`:      {"rename", "a", `literal "quote"`},
		`logs '$HOME;$(echo test)'`:         {"logs", "$HOME;$(echo test)"},
	} {
		got, err := commandArgs(line)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q %v", line, got, err)
		}
	}
	for _, line := range []string{`submit "bad`, `logs 'bad`, "status \\"} {
		if _, err := commandArgs(line); err == nil {
			t.Fatal("accepted", line)
		}
	}
}

func TestDashboardCommands(t *testing.T) {
	for _, tc := range []struct {
		line, want string
		fail       bool
	}{
		{"help", "GDAC Dispatches All Compute", false},
		{"plan ../../examples/recovery.json", "Start inference", false},
		{"plan -", "no stdin", true},
		{"--via box tui --overview", "already in the dashboard", true},
	} {
		got := dashboardCommand(context.Background(), t.TempDir(), "unused", strings.Fields(tc.line), 80)
		if got.failed != tc.fail || !strings.Contains(got.output, tc.want) {
			t.Fatal(tc.line, got)
		}
	}
	var w commandOutput
	if n, err := w.Write(make([]byte, commandLimit+3)); n != commandLimit || err != errOutputLimit || !w.truncated {
		t.Fatal(n, err, w.truncated)
	}
}

func TestCommandConfirmation(t *testing.T) {
	for line, want := range map[string]string{
		"package prune --auto --dry-run":         "",
		"node gc lab --apply":                    "yes",
		"--dir client --json retry-cancel train": "yes",
		"--via=lab kill train":                   "kill",
		"stop --help":                            "",
		"stop --dir node":                        "yes",
		"node labels lab kill":                   "",
	} {
		if got := commandConfirmation(strings.Fields(line)); got != want {
			t.Fatalf("%q: wanted %q, got %q", line, want, got)
		}
	}
}

func TestCommandRows(t *testing.T) {
	rows := commandRows("alpha beta gamma\n训练👩‍💻1234567\n", 12)
	if !slices.Equal(rows, []string{"alpha beta  ", "gamma       ", "训练👩‍💻      ", "1234567     ", "            "}) {
		t.Fatal(rows)
	}
}

func TestCommandInput(t *testing.T) {
	d := dashboardFixture()
	typeKeys(&d, "/hello:world")
	if d.command != nil || string(d.text) != "hello:world" {
		t.Fatal("stole a colon from a field")
	}
	typeKeys(&d, "\x1b:logs 'bad\r")
	if d.command.running || d.command.hint == "" {
		t.Fatal("bad quote started command")
	}
	typeKeys(&d, "\x15--via lab --json kill job\r")
	if d.command.confirm != "kill" || d.command.running {
		t.Fatal("lost confirmation")
	}
	typeKeys(&d, "yes\r")
	if d.command.running {
		t.Fatal("accepted wrong confirmation")
	}
	typeKeys(&d, "kill\r")
	b := d.command
	if !b.running || !slices.Equal(b.pending, []string{"--via", "lab", "--json", "kill", "job"}) {
		t.Fatal("incorrect pending arguments")
	}
	// No real kill is dispatched. Simulate a reply while viewing another tab.
	b.pending = nil
	typeKeys(&d, "\x1b2:")
	if d.tab != nodesTab || d.command != b || b.hidden {
		t.Fatal("lost running command")
	}
	b.running, b.result = false, &commandResult{output: "test"}
	typeKeys(&d, ":draft")
	d.input(keyUp)
	if string(d.command.text) != "--via lab --json kill job" {
		t.Fatal("lost history")
	}
	d.input(keyDown)
	if string(d.command.text) != "draft" {
		t.Fatal("lost draft")
	}
	typeKeys(&d, "\x1b:cancel a\r")
	if d.command.confirm != "yes" || d.command.running {
		t.Fatal("cancel did not prompt")
	}
	typeKeys(&d, "\x1b:\r")
	if d.command != nil {
		t.Fatal("blank command")
	}
}

func TestCommandOverlay(t *testing.T) {
	for _, width := range []int{24, 38, 51, 80, 120, 160} {
		for _, tab := range []rune{'1', '2', '3'} {
			d := dashboardFixture()
			d.color = true
			d.input(tab)
			before := d.frame(width, 24)
			typeKeys(&d, ":status")
			rows := checkedRows(t, &d, width, 24)
			if !strings.Contains(rows[22], ":status▏") {
				t.Fatal(rows[22])
			}
			d.command.result = &commandResult{output: "first\n" + strings.Repeat("训练\x1b[2J\n", 100) + "last"}
			checkedRows(t, &d, width, 12)
			d.input(keyEnd)
			frame := strings.Join(checkedRows(t, &d, width, 24), "\n")
			if !strings.Contains(frame, "last") || !strings.Contains(frame, "Command") {
				t.Fatal(frame)
			}
			typeKeys(&d, "e")
			if d.command.result != nil || string(d.command.text) != "status" {
				t.Fatal("edit lost command")
			}
			d.input(27)
			if d.frame(width, 24) != before {
				t.Fatal("changed underlying view", tab, width)
			}
		}
	}
}

func TestDashboardCommandHistory(t *testing.T) {
	for _, input := range []string{"network recover PLACEHOLDER", "gdac --json network recover --file PLACEHOLDER", "unknown-command"} {
		d := dashboardFixture()
		typeKeys(&d, ":"+input+"\r")
		if !d.command.running || !slices.Equal(d.historyLines, []string{input}) {
			t.Fatal("command did not follow normal history rules", input)
		}
		d.openCommand()
		d.input(keyUp)
		if string(d.command.text) != input {
			t.Fatal("failed to recall", input)
		}
	}
	d := dashboardFixture()
	typeKeys(&d, ":--unknown status\r")
	if d.command.running || len(d.historyLines) > 0 {
		t.Fatal("invalid global flags bypassed history checks")
	}
}

func TestDashboardRuntimeCommandsT92(t *testing.T) {
	for _, line := range []string{"runtime check --all", "runtime setup native", "node allow-unsandboxed on"} {
		d := dashboardFixture()
		typeKeys(&d, ":"+line+"\r")
		if b := d.command; b.running || b.pending != nil || b.confirm != "" || len(d.historyLines) != 0 || !strings.Contains(b.hint, "outside the TUI") {
			t.Errorf("queued or recorded %q, hint %q", line, b.hint)
		}
	}
	for input, want := range map[string]string{
		"runt":                        "runt",
		"runtime ch":                  "runtime ch",
		"gdac runtime check na":       "gdac runtime check na",
		"runtime setup ve":            "runtime setup ve",
		"node allow-uns":              "node allow-uns",
		"node insp":                   "node inspect ",
		"help runt":                   "help runtime ",
		"help runtime ch":             "help runtime check ",
		"help runtime setup na":       "help runtime setup native ",
		"gdac help runtime check --a": "gdac help runtime check --all ",
		"help node allow-uns":         "help node allow-unsandboxed ",
	} {
		var b commandBar
		b.setText(input)
		b.complete()
		if got := string(b.text); got != want || b.hint != "" {
			t.Errorf("completed %q as %q with hint %q, want %q", input, got, b.hint, want)
		}
	}
	for _, topic := range []string{"runtime check --all", "runtime setup native", "node allow-unsandboxed"} {
		reply := dashboardCommand(t.Context(), t.TempDir(), "", strings.Fields("help "+topic), 80)
		if reply.failed || !strings.Contains(reply.output, "Usage: gdac ") {
			t.Errorf("missing dashboard help for %q: %s", topic, reply.output)
		}
	}
}

func TestRevocationStaysOutOfDashboard(t *testing.T) {
	for _, input := range []string{"--dir other network revoke box", "network revoke --dir other box", "network revoke box"} {
		d := dashboardFixture()
		d.historyLines = []string{"status"}
		typeKeys(&d, ":"+input+"\r")
		b := d.command
		if b.running || b.pending != nil || b.confirm != "" || len(b.text) != 0 || !strings.Contains(b.hint, "outside the TUI") || len(d.historyLines) != 1 {
			t.Fatalf("unexpected result for %q: %+v", input, b)
		}
		d.input(keyUp)
		if string(b.text) != "status" {
			t.Fatal("saved a standalone command")
		}
		args, err := commandArgs(input)
		if err != nil {
			t.Fatal(err)
		}
		res := dashboardCommand(context.Background(), t.TempDir(), "", args, 80)
		if !res.failed || !strings.Contains(res.output, "outside the TUI") {
			t.Fatal(res)
		}
	}
	for _, line := range []string{"network recover --help", "--dir other network revoke -h", "help network recover"} {
		d := dashboardFixture()
		typeKeys(&d, ":"+line+"\r")
		if !d.command.running || d.command.confirm != "" {
			t.Fatal(line)
		}
	}
}

func TestVoterInvitationConfirmation(t *testing.T) {
	longID := strings.Repeat("a", 90) + "b"
	d := dashboardFixture()
	typeKeys(&d, ":network invite --id "+longID+" --host 127.0.0.1 --role voter --trust-voter --out x\r")
	rows := checkedRows(t, &d, 24, 12)
	if !strings.Contains(strings.ReplaceAll(strings.Join(rows, ""), " ", ""), longID) {
		t.Fatal("clipped voter ID", rows)
	}
	for _, role := range []string{"compute", "voter"} {
		line := ":--via desk network invite --id box --host 127.0.0.1 --out test.invite --role=" + role
		d := dashboardFixture()
		typeKeys(&d, line+"\r")
		if d.command.running || d.command.confirm != "" || !strings.Contains(d.command.hint, "--trust-voter") {
			t.Fatal(d.command)
		}
		typeKeys(&d, " --trust-voter\r")
		if d.command.confirm != "trust" || d.command.running {
			t.Fatal(d.command)
		}
		for _, w := range []int{24, 38, 90} {
			screen := strings.Join(checkedRows(t, &d, w, 16), "\n")
			for _, text := range []string{"Full network control", "Voter: box", "Type trust"} {
				if !strings.Contains(screen, text) {
					t.Fatal(screen)
				}
			}
		}
		typeKeys(&d, "yes\r")
		if d.command.running {
			t.Fatal("accepted generic confirmation")
		}
		typeKeys(&d, "trust\r")
		if !d.command.running || !slices.Contains(d.command.pending, "--trust-voter") {
			t.Fatal(d.command)
		}
	}
}

// Use the CLI flag parser so a gateway or --json cannot bypass a prompt.
func commandConfirmation(args []string) string {
	var opts commonOptions
	rest, err := opts.parseCommand(args)
	if err != nil {
		return ""
	}
	return operationConfirmation(rest)
}
