package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gdac/internal/cluster"
	"gdac/internal/diagnostic"
)

type cliFailure struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	} `json:"error"`
}

func TestRetiredSyntaxHasNoSideEffects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GDAC_HOME", home)
	path := filepath.Join(home, "templates", "keep.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	for line, hint := range map[string]string{
		"node sharing labels on":          "See gdac help node",
		"--node desk storage --node rent": "Use gdac --via desk package list --node rent instead.",
		"--node=desk jobs --node rent":    "--via desk jobs --node rent",
		"node desk sharing on":            "node sharing",
		"node desk":                       "node inspect desk",
		"network":                         "network list",
		"network --shortstat":             "network list",
		"template":                        "template list",
		"templates":                       "template list",
		"template remove keep":            "template rm",
		"invite --id lab":                 "network invite",
		"remove book":                     "network remove",
		"pin sample@1.0.0 false":          "package unpin",
		"gc --apply":                      "node gc",
		"prune --auto --apply":            "package prune",
		"verify a@1.0.0":                  "package verify",
		"recover --file SECRET":           "network recover",
	} {
		var out, stderr bytes.Buffer
		args := strings.Fields(line)
		if execute(args, nil, &out, &stderr) != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), hint) || strings.Contains(stderr.String(), "SECRET") {
			t.Errorf("%s -> %s %s", line, out.String(), stderr.String())
		}
		stderr.Reset()
		var v cliFailure
		if execute(append([]string{"--json"}, args...), nil, &out, &stderr) != 1 || out.Len() != 0 || json.Unmarshal(stderr.Bytes(), &v) != nil || v.Error.Code != "retired_syntax" || !strings.Contains(v.Error.Message, hint) {
			t.Errorf("JSON for %s: %s", line, stderr.String())
		}
		d := dashboardFixture()
		typeKeys(&d, ":"+line+"\r")
		b := d.command
		if b.running || b.confirm != "" || b.result == nil || !b.result.failed || !strings.Contains(b.result.output, hint) {
			t.Errorf("TUI accepted %s: %+v", line, b)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "untouched" {
		t.Fatal(err, string(b))
	}
}

func TestCommandTreeAndOptions(t *testing.T) {
	for line, want := range map[string]string{
		"node sharing -- labels on": "node labels sharing on",
		"network remove desk":       "remove desk", "node sharing desk on": "node desk sharing on", "node inspect desk": "node desk",
		"package pin sample@1.0.0": "pin sample@1.0.0", "template list -s": "templates -s", "network list -s": "network -s",
		"package list --node rent": "storage --node rent", "jobs --node rent": "jobs --node rent", "job pause": "job pause",
	} {
		var o commonOptions
		route, err := o.parseCommand(strings.Fields("--via desk " + line))
		if err != nil || o.via != "desk" || !slices.Equal(route, strings.Fields(want)) {
			t.Errorf("%s: %v %v", line, route, err)
		}
	}
	for line, want := range map[string]string{
		"package rm a@1.0.0": "invalid_argument", "package rm invalid --node desk": "invalid_argument",
		"package rm a@1.0.0 --node desk --node desk": "invalid_argument",
		"package prune --auto --apply --dry-run":     "invalid_argument",
		"--request-id hello package pin x@1.0.0":     "unsupported_operation",
		"package list --node=":                       "invalid_argument",
		"template show x":                            "unsupported_format",
		"network list --shortstat":                   "invalid_argument",
	} {
		var out, stderr bytes.Buffer
		var v cliFailure
		if execute(strings.Fields("--json "+line), nil, &out, &stderr) != 1 || out.Len() != 0 || json.Unmarshal(stderr.Bytes(), &v) != nil || v.Error.Code != want || v.Error.Message == "" {
			t.Errorf("%s got %s %s", line, out.String(), stderr.String())
		}
	}
}

func TestCommandBarGrouping(t *testing.T) {
	for line, want := range map[string]string{
		"pac": "package ", "gdac --via desk package veri": "gdac --via desk package verify ",
		"help network inv": "help network invite ", "template r": "template rm ",
	} {
		d := dashboardFixture()
		typeKeys(&d, ":"+line+"\t")
		if got := string(d.command.text); got != want {
			t.Errorf("complete %q: %q", line, got)
		}
	}
	for _, line := range []string{"network remove book", "--via desk package rm data@1.0.0 --node desk", "package unlink x@1.0.0 --node desk", "package prune --auto --apply", "node gc desk --apply", "template rm train"} {
		if commandConfirmation(strings.Fields(line)) != "yes" {
			t.Error(line)
		}
	}
	d := dashboardFixture()
	typeKeys(&d, ":template new --help\r")
	if d.draft != nil || !d.command.running {
		t.Fatal("help opened the editor")
	}
}

func TestJSONDiagnosticCodes(t *testing.T) {
	for err, want := range map[error]string{checkError{errNoMatch}: "no_match", checkError{errInconclusive}: "check_inconclusive",
		&requestError{diagnostic.Wrap("result_unknown", errors.New("lost response")), "run-17"}: "result_unknown"} {
		var b bytes.Buffer
		writeDiagnostic(&b, err)
		var v cliFailure
		if json.Unmarshal(b.Bytes(), &v) != nil || v.Error.Code != want || (want == "result_unknown" && (v.Error.RequestID != "run-17" || v.Error.Message != "lost response")) {
			t.Error(b.String())
		}
	}
}

func TestStorageEndpointAndDigest(t *testing.T) {
	entry := cluster.Participant{Role: cluster.Entry, Phase: cluster.Active}
	if got, err := storageEndpoint("desk", "book", entry); err != nil || got != "desk" {
		t.Fatal(got, err)
	}
	if _, err := storageEndpoint("book", "book", entry); diagnostic.Code(err, "") != "unsupported_operation" {
		t.Fatal(err)
	}
	voter := cluster.Participant{Role: cluster.Compute, Phase: cluster.Active}
	worker := cluster.Participant{Role: cluster.Worker, Phase: cluster.Active}
	if _, err := storageEndpoint("book", "desk", voter); diagnostic.Code(err, "") != "target_mismatch" {
		t.Fatal(err)
	}
	if got, err := storageEndpoint("desk", "rent", worker); err != nil || got != "desk" {
		t.Fatal(got, err)
	}
	if got, err := storageEndpoint("", "rent", worker); err != nil || got != "" {
		t.Fatal(got, err)
	}
	digest := strings.Repeat("a", 64)
	for _, args := range []string{"import /data a@1.0.0 --expected-digest " + digest, "link --expected-digest=" + digest + " /data a@1.0.0 --node rent"} {
		if a, err := parseStorage(strings.Fields(args)); err != nil || a.ExpectedDigest != digest {
			t.Fatal(a, err)
		}
	}
	for _, args := range []string{"import /data a@1.0.0 --expected-digest short", "pin a@1.0.0 --expected-digest " + digest, "link /data a@1.0.0 --expected-digest " + digest + " --expected-digest=" + digest} {
		if _, err := parseStorage(strings.Fields(args)); err == nil {
			t.Fatal(args)
		}
	}
}

func TestDashboardPublicationRequiresConfirmation(t *testing.T) {
	for _, key := range []rune{27, '\r', 'y'} {
		d := dashboardFixture()
		d.openCommand()
		args := []string{"package", "link", "/data", "a@1.0.0", "--node", "rent", "--expected-digest", strings.Repeat("a", 64)}
		d.finishCommand(commandResult{publish: args})
		d.commandInput(key)
		if key != 'y' {
			if d.command != nil {
				t.Fatal("default must cancel")
			}
		} else if !d.command.running || !slices.Equal(d.command.pending, args) || d.command.result != nil {
			t.Fatal("changed approval")
		}
	}
}
