package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/packages"
)

func TestNetworkForgetT78(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Readiness == "ready" })
	r.reject("--json", "network", "forget", "rent")
	if got := r.reject("network", "forget", "rent", "--yes"); !strings.Contains(got, "offline") {
		t.Fatal(got)
	}
	job := r.file("train.toml", `name="train"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[requires.gpu]
vram="1 GiB"
[commands]
start="sleep 4"
on_failure="echo unexpected"
`)
	id := strings.Fields(r.cli("submit", job))[0]
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id].Status() == "running" })
	r.stop("rent")
	next := r.file("next.toml", `name="report"
[requires]
ram="1 GiB"
[requires.node]
id="n0"
[requires.gpu]
vram="1 GiB"
[commands]
start="true"
`)
	report := strings.Fields(r.cli("submit", next, "--require", id+":closed"))[0]
	blocked := strings.Fields(r.cli("submit", next, "--name", "evaluate", "--require", id+":success"))[0]
	before := r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Presence == "offline" })
	if j := before.Jobs[id]; j.Result != "" || j.Allocation == nil || before.Jobs[report].Started {
		t.Fatalf("mere outage closed job: %+v", j)
	}
	r.reject("network", "remove", "rent")
	r.reject("package", "forget", "--broken", "--node", "rent", "--apply")
	var members map[string]cluster.Participant
	raw := r.cli("--json", "network", "forget", "rent", "--yes")
	if json.Unmarshal([]byte(raw), &members) != nil || members["rent"].ForgottenAt == 0 || members["rent"].Phase != cluster.Removed {
		t.Fatal(raw)
	}
	after := r.wait("n0", func(s api.Status) bool { return s.Jobs[report].Result == control.Succeeded })
	j := after.Jobs[id]
	if j.Result != control.Failed || j.Problem != control.NodeForgotten || j.ClosedAt == 0 || j.Allocation != nil || len(j.Attempts) != 1 || !j.Latest().Forgotten || j.Latest().Released || j.Latest().OnFailure != nil || after.Jobs[blocked].Started {
		t.Fatalf("incorrect closure: %+v, %+v", j, j.Latest())
	}
	if got := r.cli("job", id); !strings.Contains(got, control.NodeForgotten) {
		t.Fatal(got)
	}
	originalTime := members["rent"].ForgottenAt
	members = nil
	if got := r.cli("--json", "network", "forget", "rent", "--yes"); json.Unmarshal([]byte(got), &members) != nil || members["rent"].ForgottenAt != originalTime {
		t.Fatal(got)
	}
	r.stop("n0")
	r.start("n0")
	restored := r.wait("n0", func(s api.Status) bool { return s.Health["n0"].Readiness == "ready" })
	if restored.Jobs[id].ClosedAt != j.ClosedAt || len(restored.Jobs[id].Attempts) != 1 || restored.Jobs[blocked].Started {
		t.Fatal("restart changed history")
	}
}

func TestNetworkForgetVoterT78(t *testing.T) {
	r := newRig(t, 3)
	r.wait("n0", func(s api.Status) bool { return s.Health["n2"].Presence == "online" })
	r.stop("n2")
	r.wait("n0", func(s api.Status) bool { return s.Health["n2"].Presence == "offline" })
	r.cli("--via", "n0", "network", "forget", "n2", "--yes")
	r.wait("n0", func(s api.Status) bool {
		var n cluster.Network
		return r.client.Call(t.Context(), "n0", "/v1/network", nil, &n.Nodes) == nil && n.Nodes["n2"].Phase == cluster.Removed && n.Nodes["n2"].ForgottenAt != 0 && len(n.Voters()) == 2
	})
}

func TestPackageForgetT79(t *testing.T) {
	r := newRig(t, 1)
	r.wait("n0", func(s api.Status) bool { return s.Health["n0"].Readiness == "ready" })
	dir := r.dir + "/deployment/nodes/n0"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inspect := func(ref string) *control.Version {
		t.Helper()
		var c control.Catalog
		must(json.Unmarshal([]byte(r.cli("--json", "package", "inspect", ref)), &c))
		v := c.Versions[ref]
		if v == nil {
			t.Fatalf("lost version %s", ref)
		}
		return v
	}
	const suffix = "@1.0.0"
	obj := map[string]string{}
	for _, name := range []string{"bad", "gone", "healed", "pinned", "unsafe", "good"} {
		src := dir + "/inbox/" + name
		must(os.MkdirAll(src, 0700))
		must(os.WriteFile(src+"/value", []byte(name), 0600))
		ref := name + suffix
		r.cli("package", "import", src, ref)
		obj[name] = dir + "/packages/objects/" + inspect(ref).Digest
	}
	r.cli("package", "pin", "pinned"+suffix, "--node", "n0")
	for _, name := range []string{"bad", "healed", "pinned"} {
		must(os.WriteFile(obj[name]+"/value", []byte("broken data"), 0600))
	}
	must(os.Rename(obj["gone"], dir+"/moved"))
	must(os.Rename(obj["unsafe"], dir+"/other"))
	must(os.Symlink(dir+"/other", obj["unsafe"]))
	r.reject("package", "verify", "healed"+suffix)
	if inspect("healed" + suffix).Replicas["n0"].Integrity != packages.Corrupted {
		t.Fatal("missing integrity report")
	}
	run := func(extra ...string) map[string]api.Cleanup {
		t.Helper()
		var rows []api.Cleanup
		must(json.Unmarshal([]byte(r.cli(append([]string{"--json", "package", "forget", "--broken", "--node", "n0"}, extra...)...)), &rows))
		out := map[string]api.Cleanup{}
		for _, row := range rows {
			out[strings.TrimSuffix(row.Ref, suffix)] = row
		}
		return out
	}
	rows := run()
	if len(rows) != len(obj) || rows["gone"].Integrity != packages.Missing || rows["bad"].Integrity != packages.Corrupted || rows["unsafe"].Integrity != packages.Unknown || rows["pinned"].Reason != "pinned" || rows["bad"].Forgotten || len(inspect("gone"+suffix).Replicas) != 1 {
		t.Fatal(rows)
	}
	must(os.WriteFile(obj["healed"]+"/value", []byte("healed"), 0600))
	r.reject("package", "forget", "good"+suffix, "--node", "n0")
	rows = run("--apply")
	for name, path := range obj {
		want := name == "bad" || name == "gone"
		v := inspect(name + suffix)
		if rows[name].Forgotten != want || rows[name].Bytes != 0 || (len(v.Replicas) == 0) != want || !strings.HasSuffix(path, v.Digest) {
			t.Fatalf("%s: %+v %+v", name, rows[name], v)
		}
	}
	if data, err := os.ReadFile(obj["bad"] + "/value"); err != nil || string(data) != "broken data" {
		t.Fatal("files changed", err)
	}
	r.reject("package", "import", dir+"/inbox/good", "bad"+suffix)
	r.cli("package", "import", dir+"/inbox/gone", "gone"+suffix)
	if len(inspect("gone"+suffix).Replicas) != 1 {
		t.Fatal("could not restore same version")
	}
}
