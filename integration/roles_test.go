package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/local"
)

func (r *rig) enrollRole(id, role string, port int) string {
	r.t.Helper()
	dest := r.dir + "/" + id
	args := []string{"network", "invite", "--dir", r.dir + "/deployment", "--id", id, "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--role", role, "--out", dest + ".invite"}
	if role == "voter" || role == "compute" {
		args = append(args, "--trust-voter")
	}
	if role == "worker" {
		args = append(args, "--virtual", "16GiB")
	}
	r.cli(args...)
	r.cli("network", "join", "--dir", dest, dest+".invite")
	dir := dest + "/nodes/" + id
	r.startDir(id, dir)
	return dir
}

func TestWorkerOutageT10T13T65(t *testing.T) {
	r := newRig(t, 1)
	port := ports(t, 1)[0]
	dir := r.enrollRole("rented", "worker", port)
	var n config.Node
	if err := local.Read(dir+"/config.json", &n); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/control"); !os.IsNotExist(err) || n.Token != "" || len(n.Members) != 0 || n.Kind() != cluster.Worker {
		t.Fatal("worker received control access")
	}
	c, err := api.WorkerClient(dir, n)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Call(t.Context(), "", "/v1/status", nil, new(api.Status)); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal("worker read operator status", err)
	}
	if err = c.Call(t.Context(), "", "/v1/actions", control.Action{Kind: "cancel"}, new(any)); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal("worker has operator privileges", err)
	}
	if err = c.Call(t.Context(), "", "/v1/storage", api.StorageAction{Kind: "gc", Target: "rented", Apply: true}, new(any)); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatal("worker authorized its own storage request", err)
	}
	st := r.wait("n0", func(st api.Status) bool { return st.Fleet.Live("rented") })
	if len(st.Gateways) != 1 || st.Gateways["n0"] == "" || st.Leader != "n0" || !strings.Contains(r.cli("network", "list"), "rented  worker  active") {
		t.Fatal("worker became a gateway or a voter")
	}
	var net cluster.Network
	if err = r.client.Call(t.Context(), "", "/v1/network", nil, &net.Nodes); err != nil || len(net.Voters()) != 1 {
		t.Fatal("unexpected voters", net, err)
	}
	// Control requests go to a trusted endpoint even when editing a worker.
	r.reject("--via", "rented", "node", "sharing", "rented", "off")
	r.cli("--via", "n0", "node", "labels", "rented", "training")
	r.cli("node", "backfill", "rented", "on")
	path := r.dir + "/deployment/nodes/n0/inbox/data"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"/value", []byte("ready\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r.cli("package", "import", path, "test@1.0.0")
	job := r.file("remote.toml", `name="remote"
[requires]
ram="1 GiB"
[requires.node]
id="rented"
labels=["training"]
[requires.gpu]
vram="8 GiB"
[requires.package]
input={name="test",version="1.0.0"}
[commands]
start="cat inputs/input/value; echo start >>outputs/count; for i in $(seq 1200); do test -f outputs/end && exit 0; sleep 0.05; done; exit 1"
finalize="echo done >outputs/result"
`)
	id := strings.Fields(r.cli("submit", job, "--auto-transfer"))[0]
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Status() == "running" })
	if got := r.reject("node", "labels", "rented", ""); !strings.Contains(got, "required") {
		t.Fatal("removed an assigned label", got)
	}
	if got := r.cli("logs", id); got != "ready\n" {
		t.Fatal(got)
	}
	// Idle fit remains true while a job is using this worker.
	preview := []string{"check", job, "--name", "future"}
	if got := r.cli(preview...); !strings.Contains(got, "input=test@1.0.0") {
		t.Fatal(got)
	}
	r.stop("rented")
	waiting := r.wait("n0", func(s api.Status) bool { return s.Health["rented"].Presence == "unconfirmed" })
	if h := waiting.Health["rented"]; h.LastSeenAt == 0 || h.Readiness != "unavailable" ||
		waiting.Jobs[id].Allocation == nil || waiting.Jobs[id].Result != "" || len(waiting.Jobs[id].Attempts) != 1 {
		t.Fatal("missed heartbeat lost execution state", h)
	}
	if got := r.cliExit(1, preview...); strings.Contains(got, "hardware matches") {
		t.Fatal("used a stale heartbeat", got)
	}
	st = r.wait("n0", func(s api.Status) bool { _, ok := s.Fleet["rented"]; return !ok })
	if !strings.Contains(r.cli("status"), "unknown") {
		t.Fatal("lost execution should display unknown")
	}
	for _, cmd := range []string{"job", "status", "jobs"} {
		args := []string{"--json", cmd}
		if cmd != "jobs" {
			args = append(args, id)
		}
		data := r.cli(args...)
		if cmd != "jobs" {
			data = "[" + data + "]"
		}
		var rows []struct {
			control.Job
			State, Reason, Node string
		}
		if err := json.Unmarshal([]byte(data), &rows); err != nil || len(rows) != 1 || rows[0].State != "unknown" || rows[0].Reason != "node offline" || rows[0].Node != "rented" || len(rows[0].Attempts) != 1 {
			t.Fatal(cmd, err, data)
		}
	}
	if st.Jobs[id].Allocation == nil || len(st.Jobs[id].Attempts) != 1 || st.Jobs[id].ClosedAt != 0 {
		t.Fatal("lost or closed the disconnected worker's job")
	}
	if got := r.reject("network", "remove", "rented"); !strings.Contains(got, "owns job") {
		t.Fatal(got)
	}
	localJob := r.file("local.toml", `name="local"
[requires]
ram="1 GiB"
[requires.gpu]
vram="2 GiB"
[commands]
start="echo local"
`)
	other := strings.Fields(r.cli("submit", localJob))[0]
	r.wait("n0", func(s api.Status) bool { return s.Jobs[other].Result == control.Succeeded })
	if err = os.WriteFile(dir+"/work/outputs/"+id+"/end", nil, 0600); err != nil {
		t.Fatal(err)
	}
	r.startDir("rented", dir)
	st = r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Result == control.Succeeded && s.Jobs[id].Allocation == nil })
	if len(st.Jobs[id].Attempts) != 1 || !st.Jobs[id].Latest().Finalize.OK() {
		t.Fatal("worker replayed on restart")
	}
	if n := st.Fleet["rented"]; !n.Ephemeral || n.Policy == nil || n.Policy.Revision != 2 ||
		!n.Hardware.Backfill || strings.Join(n.Hardware.Labels, ",") != "training" {
		t.Fatal("worker lost policy or retention safeguards after restart", n)
	}
	var receipt map[string]string
	result := r.cli("--json", "fetch", id, r.dir+"/result")
	if err := json.Unmarshal([]byte(result), &receipt); err != nil || receipt["job_id"] != id || receipt["directory"] != r.dir+"/result" {
		t.Fatal(err, result)
	}
	if b, err := os.ReadFile(r.dir + "/result/count"); err != nil || string(b) != "start\n" {
		t.Fatal("duplicate execution", string(b), err)
	}
	r.cli("network", "leave", "--dir", dir)
	if !strings.Contains(r.cli("network", "list"), "rented  worker  removed") {
		t.Fatal("worker did not retire")
	}
	r.cli("network", "revoke", "--dir", r.dir+"/deployment", "rented")
}

func TestVotingOnlyMembership(t *testing.T) {
	r := newRig(t, 1)
	ps := ports(t, 3)
	r.enrollRole("rented", "worker", ps[2])
	for i, p := range ps[:2] {
		id := fmt.Sprintf("vote%d", i)
		r.enrollRole(id, "voter", p)
		r.wait("n0", func(s api.Status) bool { return s.Fleet[id].Session != "" })
	}
	// Confirm the worker has learned both alternative control endpoints.
	var gateways map[string]string
	r.wait("n0", func(s api.Status) bool {
		return local.Read(r.dir+"/rented/nodes/rented/gateways.json", &gateways) == nil && len(gateways) == 3
	})
	r.stop("n0")
	s := r.wait("vote0", func(s api.Status) bool {
		return strings.HasPrefix(s.Leader, "vote") && len(s.Fleet) == 3 && s.Fleet.Live("rented") &&
			s.Health["vote0"].Presence == "online" && s.Health["vote1"].Presence == "online" &&
			s.Health["rented"].Readiness == "ready"
	})
	for id, n := range s.Fleet {
		if id == "rented" {
			continue
		}
		if len(n.Hardware.GPUs) != 0 || n.Hardware.Unavailable == "" || n.Policy != nil || s.Health[id].Readiness != "" {
			t.Fatal("voter advertised compute")
		}
	}
	r.reject("node", "sharing", "vote0", "on")
	r.cli("--via", "vote0", "node", "backfill", "rented", "on")
	if got := r.cli("--via", "vote1", "node", "inspect", "rented"); !strings.Contains(got, "Backfill On") {
		t.Fatal("new majority did not apply worker settings", got)
	}
	if len(s.Plan.Nodes) != 1 {
		t.Fatal("non-compute node in scheduler plan")
	}
	file := r.file("failover.toml", `name="after-election"
[requires]
ram="1 GiB"
[requires.gpu]
vram="1 GiB"
[commands]
start="exit 42"
on_failure="echo handled >outputs/failed"
`)
	id := strings.Fields(r.cli("submit", file))[0]
	st := r.wait("vote0", func(s api.Status) bool { return s.Jobs[id].Result == control.Failed && s.Jobs[id].Allocation == nil })
	if st.Jobs[id].ClosedAt == 0 {
		t.Fatal("missing closure time for failed worker job")
	}
	if a := st.Jobs[id].Latest(); a.Node != "rented" || a.OnFailure == nil || !a.OnFailure.OK() {
		t.Fatal("worker did not receive separate failure hook grant", a)
	}
	if !strings.Contains(r.cli("network", "list"), "vote0  voter  active") {
		t.Fatal("wrong voting role")
	}
}
