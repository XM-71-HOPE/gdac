package main

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestCommandArgs(t *testing.T) {
	for line, want := range map[string][]string{
		"  ":                                 nil,
		"gdac":                               {"help"},
		`gdac --node box node box labels ""`: {"--node", "box", "node", "box", "labels", ""},
		`submit 'a b.toml' --name="new 训练"`:  {"submit", "a b.toml", "--name=new 训练"},
		`fetch job folder\ name`:             {"fetch", "job", "folder name"},
		`rename a "literal \"quote\""`:       {"rename", "a", `literal "quote"`},
		`logs '$HOME;$(echo test)'`:          {"logs", "$HOME;$(echo test)"},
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
		{"--node box tui --overview", "already in the dashboard", true},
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
		"prune --auto --dry-run":                 "",
		"--node lab gc --apply":                  "yes",
		"--dir client --json retry-cancel train": "yes",
		"--node=lab kill train":                  "kill",
		"stop --help":                            "",
		"stop --dir node":                        "yes",
		"node lab labels kill":                   "",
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
	typeKeys(&d, "\x15--node lab --json kill job\r")
	if d.command.confirm != "kill" || d.command.running {
		t.Fatal("lost confirmation")
	}
	typeKeys(&d, "yes\r")
	if d.command.running {
		t.Fatal("accepted wrong confirmation")
	}
	typeKeys(&d, "kill\r")
	b := d.command
	if !b.running || !slices.Equal(b.pending, []string{"--node", "lab", "--json", "kill", "job"}) {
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
	if string(d.command.text) != "--node lab --json kill job" {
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
