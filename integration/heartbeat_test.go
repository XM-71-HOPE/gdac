package integration

import (
	"os"
	"strings"
	"syscall"
	"testing"

	"gdac/internal/api"
)

// Stop every daemon, explicitly resigning the voter but leaving the remote
// leases on disk. The next majority must not confirm them on a fast reboot.
func TestHeartbeatRestartT10T65(t *testing.T) {
	r := newRig(t, 1)
	p := ports(t, 2)
	worker := r.enrollRole("rented", "worker", p[0])
	entry := r.enrollRole("relay", "entry", p[1])
	ready := func(s api.Status) bool {
		return s.Health["n0"].Readiness == "ready" && s.Health["rented"].Readiness == "ready" && s.Health["relay"].Presence == "online"
	}
	before := r.wait("n0", ready)
	if h := before.Health["relay"]; h.Readiness != "" || h.LastSeenAt == 0 {
		t.Fatal(h)
	}
	r.stop("rented")
	r.stop("relay")
	voter := r.procs["n0"]
	if err := voter.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := voter.Wait(); err != nil {
		t.Fatal(err)
	}
	delete(r.procs, "n0")
	r.start("n0")
	st := r.wait("n0", func(s api.Status) bool { return s.Health["n0"].Readiness == "ready" })
	for _, id := range []string{"rented", "relay"} {
		h := st.Health[id]
		if st.Fleet[id].Session != before.Fleet[id].Session || h.Presence != "unconfirmed" || h.LastSeenAt != 0 || h.Readiness == "ready" {
			t.Fatalf("restored registration %s misreported: %+v", id, h)
		}
	}
	if got := r.cli("status", "--shortstat"); !strings.Contains(got, "1/3 online, 2 unconfirmed, 1 ready") {
		t.Fatal(got)
	}
	r.wait("n0", func(s api.Status) bool {
		return s.Health["rented"].Presence == "offline" && s.Health["relay"].Presence == "offline"
	})
	r.startDir("rented", worker)
	r.startDir("relay", entry)
	r.wait("n0", ready)
}

// Simulate a failing driver with a temporary executable. Never probe a GPU.
func TestHeartbeatWithoutGPU(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/nvidia-smi", []byte("#!/bin/sh\nexit 17\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	r := buildRig(t, 1, false)
	st := r.wait("n0", func(s api.Status) bool {
		return s.Health["n0"].Presence == "online" && strings.Contains(s.Fleet["n0"].Hardware.Unavailable, "GPU sample failed")
	})
	if st.Health["n0"].Readiness != "unavailable" || st.Fleet.Live("n0") || len(st.Plan.Nodes) > 0 {
		t.Fatalf("failed GPU probe gave capacity: %+v", st.Health)
	}
	if got := r.cli("nodes", "--presence", "online", "--readiness", "unavailable"); !strings.Contains(got, "GPU sample failed") || !strings.Contains(got, "online") {
		t.Fatal(got)
	}
}
