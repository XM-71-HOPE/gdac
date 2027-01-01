package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/runcheck"
)

// T92. Only 'docker version' is simulated. The daemon, CLI, registration and
// refresh channel are real. No Docker socket or host credentials are used.
func TestRuntimeRefreshT92(t *testing.T) {
	bin := t.TempDir()
	shim := filepath.Join(bin, "docker")
	set := func(code string) {
		if err := os.WriteFile(shim, []byte("#!/bin/sh\ntest \"$1\" = version || exit 2\nexit "+code+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	set("1")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r := newRig(t, 1)
	wait := func(status string) {
		r.wait("n0", func(s api.Status) bool {
			inv := s.Fleet["n0"].Runtimes
			return inv["native"].Status == "available" && inv["docker"].Status == status
		})
	}
	wait("unavailable")
	// A check must run in the daemon's environment, even with no CLI tools in PATH.
	t.Setenv("PATH", t.TempDir())
	check := func(kind, status string) {
		t.Helper()
		var result runcheck.Report
		data := r.cli("--json", "runtime", "check", kind, "--dir", filepath.Join(r.dir, "deployment/nodes/n0"))
		if err := json.Unmarshal([]byte(data), &result); err != nil || result.Runtimes["docker"].Status != status {
			t.Fatal(data, err)
		}
		wait(status)
	}
	set("0")
	check("docker", "available")
	set("1")
	check("--all", "unavailable")
}

// Rechecking a repaired runtime must unblock the original job. The failed
// preflight is simulated. The eventual command runs under real Bubblewrap.
func TestRuntimeQueueT92(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bubblewrap required")
	}
	bin := t.TempDir()
	broken := filepath.Join(bin, "bwrap")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r := newRig(t, 1)
	r.wait("n0", func(s api.Status) bool {
		return s.Health["n0"].Readiness == "ready" && s.Fleet["n0"].Runtimes["native"].Status == control.RuntimeUnavailable
	})
	const script = "echo ran-once"
	check := r.cliExit(1, "--json", "check", "--details", "--ram", "128MiB", "--", script)
	if !strings.Contains(check, "runtime_unavailable") {
		t.Fatal(check)
	}
	id := strings.Fields(r.cli("submit", "--ram", "128MiB", "--", script))[0]
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	// Repairing the executable does not overwrite the last report.
	if out := r.cli("plan", "--live"); !strings.Contains(out, "native runtime unavailable") {
		t.Fatal(out)
	}
	r.cli("runtime", "check", "native", "--dir", filepath.Join(r.dir, "deployment/nodes/n0"))
	st := r.wait("n0", func(s api.Status) bool {
		j := s.Jobs[id]
		return j != nil && j.Result != "" && j.Allocation == nil
	})
	if j := st.Jobs[id]; j.Result != control.Succeeded || len(j.Attempts) != 1 || r.cli("logs", id) != "ran-once\n" {
		t.Fatalf("expected one successful execution after refresh: %+v", j)
	}
}
