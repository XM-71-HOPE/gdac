package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Compare the actual command switches with the help index. Flag switches
// within a command (e.g. switch args[i] in submit) are not top-level verbs.
func TestHelpCoversDispatchedCommands(t *testing.T) {
	verbs := map[string]bool{}
	for _, path := range []string{"main.go", "client.go"} {
		tree, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for n := range ast.Preorder(tree) {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok || sw.Tag == nil {
				continue
			}
			switch types.ExprString(sw.Tag) {
			case "args[0]", "a.Kind":
			default:
				continue
			}
			for _, branch := range sw.Body.List {
				for _, expr := range branch.(*ast.CaseClause).List {
					word, err := strconv.Unquote(expr.(*ast.BasicLit).Value)
					if err != nil {
						t.Fatal(err)
					}
					if !helpFlag(word) {
						verbs[word] = true
					}
				}
			}
		}
	}
	var index bytes.Buffer
	if err := run([]string{"help"}, nil, &index); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(index.String(), "\n") {
		if strings.HasPrefix(line, "  ") {
			name := strings.Fields(line)[0]
			if seen[name] {
				t.Errorf("duplicate command %q", name)
			}
			seen[name] = true
		}
	}
	if !maps.Equal(verbs, seen) {
		t.Fatalf("commands: %v\nhelp: %v", slices.Sorted(maps.Keys(verbs)), slices.Sorted(maps.Keys(seen)))
	}
	t.Setenv("GDAC_ROOT", t.TempDir())
	t.Setenv("GDAC_HOME", t.TempDir())
	t.Setenv("GDAC_NODE_DIR", t.TempDir())
	for name := range seen {
		var topic, flag bytes.Buffer
		if err := run([]string{"help", name}, nil, &topic); err != nil {
			t.Fatal(name, err)
		}
		if err := run([]string{name, "--help"}, nil, &flag); err != nil {
			t.Fatal(name, err)
		}
		if !strings.HasPrefix(topic.String(), "Usage: gdac "+name) || flag.String() != topic.String() {
			t.Errorf("%s help mismatch: %s vs %s", name, topic.String(), flag.String())
		}
		if commandConfirmation([]string{name, "--help"}) != "" {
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
