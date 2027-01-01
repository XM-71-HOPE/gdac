package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/config"
	"gdac/internal/local"
	"gdac/internal/runcheck"
)

func TestLocalRuntimeSetup(t *testing.T) {
	dir := t.TempDir()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GDAC_NODE_DIR", dir)
	node := config.Node{Version: config.Version, Machine: config.Machine{ID: "w", Role: "worker"}}
	if err := local.Write(filepath.Join(dir, "config.json"), node); err != nil {
		t.Fatal(err)
	}
	run := func(ok bool, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		code := execute(args, nil, &out, &errs)
		if (code == 0) != ok {
			t.Fatalf("%v code %d out %s err %s", args, code, &out, &errs)
		}
		if ok {
			return out.String()
		}
		return errs.String()
	}
	for _, name := range runcheck.Names() {
		for range 2 {
			s := run(true, "--json", "runtime", "setup", name, "--dir", dir)
			if !strings.Contains(s, `"configured": true`) || !strings.Contains(s, `"changed": false`) {
				t.Fatal(s)
			}
		}
	}
	var r runcheck.Report
	out := run(true, "runtime", "check", "--all", "--json")
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Node != "w" || len(r.Runtimes) != 3 || r.Runtimes["native"].Backend != "bubblewrap" || r.Runtimes["venv"].Status != "unavailable" || r.Runtimes["docker"].Status != "unavailable" {
		t.Fatal(out, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("unexpected write", entries, err)
	}
	for _, cmd := range []string{"check", "setup"} {
		run(false, "--via", "w", "runtime", cmd, "native")
		run(false, "runtime", cmd, "native", "--dir", dir, "--dir", dir)
		run(false, "runtime", cmd, "native", "--allow-unix")
		run(false, "runtime", cmd, "native", "--allow-unix-gpu", "GPU-abc")
		run(false, "runtime", cmd, "unknown")
		run(false, "runtime", cmd, "native", "docker")
		if r := dashboardCommand(t.Context(), dir, "", []string{"runtime", cmd, "native"}, 100); !r.failed {
			t.Fatal("dashboard accepted local operation", cmd)
		}
		run(true, "help", "runtime", cmd, "native")
	}
	run(false, "--via", "w", "node", "allow-unsandboxed", "on")
	run(false, "node", "allow-unsandboxed", "w", "on")
	run(false, "runtime", "check")
	run(false, "runtime", "setup", "--all")
	run(false, "runtime", "check", "--all", "--allow-unsandboxed")
	if r := dashboardCommand(t.Context(), dir, "", []string{"node", "allow-unsandboxed", "on"}, 100); !r.failed {
		t.Fatal("dashboard edited local permission")
	}
	t.Setenv("PATH", t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "runtime-native.json"), []byte(`{"allow_unix":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	out = run(true, "--json", "runtime", "check", "native")
	if !strings.Contains(out, "unavailable") || !strings.Contains(out, "disabled") {
		t.Fatal(out)
	}
}
