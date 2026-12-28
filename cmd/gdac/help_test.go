package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestHelpCoversDispatchedCommands(t *testing.T) {
	seen := map[string]bool{}
	for _, parent := range append([]string{""}, commandNames("")...) {
		for _, word := range commandNames(parent) {
			name := strings.TrimSpace(parent + " " + word)
			if seen[name] {
				t.Fatal("duplicate command", name)
			}
			seen[name] = true
		}
	}
	t.Setenv("GDAC_ROOT", t.TempDir())
	t.Setenv("GDAC_HOME", t.TempDir())
	t.Setenv("GDAC_NODE_DIR", t.TempDir())
	for name := range seen {
		var topic, flag bytes.Buffer
		if err := run(strings.Fields("help "+name), nil, &topic); err != nil {
			t.Fatal(name, err)
		}
		if err := run(strings.Fields(name+" --help"), nil, &flag); err != nil {
			t.Fatal(name, err)
		}
		if !strings.HasPrefix(topic.String(), "Usage: gdac "+name) || flag.String() != topic.String() {
			t.Errorf("%s help mismatch: %s vs %s", name, topic.String(), flag.String())
		}
		if commandConfirmation(strings.Fields(name+" --help")) != "" {
			t.Errorf("asked to confirm help for %s", name)
		}
	}
}

func TestOfflineHelp(t *testing.T) {
	for _, line := range []string{"help start", "start -h", "--dir missing start --help"} {
		got := dashboardCommand(context.Background(), t.TempDir(), "", strings.Fields(line), 80)
		if got.failed || !strings.Contains(got.output, "daemon.log") || !strings.Contains(got.output, "gdacd --dir NODE_DIR") {
			t.Fatal(line, got)
		}
	}
	var out bytes.Buffer
	if err := run([]string{"--dir", "missing", "nonexistent"}, nil, &out); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatal("unknown command accepted")
	}
	d := dashboardFixture()
	typeKeys(&d, ":new --help\r")
	if d.draft != nil || d.command == nil || !d.command.running {
		t.Fatal("help entered the editor")
	}
}
