package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/buildinfo"
	"gdac/internal/local"
)

func TestInformationWithoutNode(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GDAC_ROOT", root)
	t.Setenv("GDAC_NODE_DIR", "")
	for _, args := range [][]string{{"-h"}, {"--help"}, {"--version"}, {"--json", "--version"}, {"--version", "--json"}} {
		var out, stderr bytes.Buffer
		if code := execute(args, &out, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatal(args, code, stderr.String())
		}
		if args[0] == "-h" || args[0] == "--help" {
			for _, term := range []string{"foreground", "--dir", "GDAC_NODE_DIR", "GDAC_ROOT", "~/.gdac", "local.json", "gdac start", "gdac stop", "--version", "--json"} {
				if !strings.Contains(out.String(), term) {
					t.Errorf("missing %q in %q", term, out.String())
				}
			}
			continue
		}
		var want bytes.Buffer
		if err := buildinfo.Write(&want, "gdacd", len(args) == 2); err != nil || out.String() != want.String() {
			t.Fatal(args, out.String(), err)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestBadArguments(t *testing.T) {
	t.Setenv("GDAC_ROOT", t.TempDir())
	t.Setenv("GDAC_NODE_DIR", "")
	for _, args := range [][]string{
		{"unexpected"}, {"--unknown"}, {"--json"}, {"--version=false"}, {"--version", "extra"}, {"--version", "--version"},
		{"--help", "extra"}, {"--json", "--help"}, {"--dir"}, {"--dir="}, {"--dir", "--version"}, {"--dir", "n", "extra"},
		{"--dir", "n", "--dir", "m"}, {"--dir", "n", "--version"}, {"--version", "--dir", "n"},
	} {
		var out, stderr bytes.Buffer
		if code := execute(args, &out, &stderr); code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "usage:") {
			t.Errorf("%q: %d %q %q", args, code, out.String(), stderr.String())
		}
	}
}

func TestForegroundNodeSelection(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GDAC_ROOT", root)
	t.Setenv("GDAC_NODE_DIR", "")
	if err := local.Write(filepath.Join(root, "local.json"), "desk"); err != nil {
		t.Fatal(err)
	}
	if got, err := nodeDir(nil); err != nil || got != filepath.Join(root, "nodes", "desk") {
		t.Fatal(got, err)
	}
	t.Setenv("GDAC_NODE_DIR", "environment")
	if got, err := nodeDir(nil); err != nil || got != "environment" {
		t.Fatal(got, err)
	}
	for _, args := range [][]string{{"--dir", "explicit"}, {"--dir=explicit"}, {"-dir", "explicit"}, {"-dir=explicit"}} {
		if got, err := nodeDir(args); err != nil || got != "explicit" {
			t.Fatal(args, got, err)
		}
	}
}
