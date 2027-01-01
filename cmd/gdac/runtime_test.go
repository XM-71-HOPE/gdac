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
	"gdac/internal/runtime"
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
	for _, s := range []string{
		run(true, "--json", "runtime", "setup", "native", "--dir", dir),
		run(true, "runtime", "setup", "native", "--json"),
	} {
		var r runtime.NativeReport
		if err := json.Unmarshal([]byte(s), &r); err != nil || r.Backend != "bubblewrap" || r.UnixAllowed || r.Changed || r.Node != "w" {
			t.Fatal(s, err)
		}
	}
	uuid := "GPU-00000000-0000-0000-0000-000000000001"
	for _, value := range []string{"0", "", "MIG-00000000-0000-0000-0000-000000000001", uuid} {
		run(false, "runtime", "setup", "native", "--allow-unix-gpu", value)
	}
	run(false, "runtime", "setup", "native", "--allow-unix-gpu", uuid, "--allow-unix-gpu", uuid)
	run(false, "runtime", "setup", "native", "--allow-unix-gpu", uuid, "--allow-unix", "--uid-range", "45101-45102", "--read-gid", "45120")
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("changed node directory", entries, err)
	}
	for _, s := range []string{run(true, "runtime", "setup", "native", "--help"), run(true, "help", "runtime", "setup", "native"), run(true, "runtime", "setup", "native", "--dir", dir, "-h")} {
		if !strings.Contains(s, "--allow-unix") || !strings.Contains(s, "--read-gid") || !strings.Contains(s, "--allow-unix-gpu") {
			t.Fatal(s)
		}
	}
	run(false, "--via", "w", "runtime", "setup", "native")
	run(false, "runtime", "setup", "native", "--dir", dir, "--dir", dir)
	run(false, "runtime", "setup", "venv")
	run(false, "runtime", "setup", "native", "--uid-range", "45101-45102")
	run(false, "runtime", "setup", "native", "--allow-unix")
	run(false, "runtime", "setup", "native", "--unexpected")
	if r := dashboardCommand(t.Context(), dir, "", []string{"runtime", "setup", "native"}, 100); !r.failed {
		t.Fatal("TUI allowed local setup", r)
	}
	t.Setenv("PATH", t.TempDir())
	if problem := run(false, "runtime", "setup", "native", "--json"); !json.Valid([]byte(problem)) || !strings.Contains(problem, "Bubblewrap") {
		t.Fatal(problem)
	}
}
