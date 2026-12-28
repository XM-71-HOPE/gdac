package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/local"
	"gdac/internal/packages"
)

// Exercise the laptop case with a real relay, a voter with a virtual GPU,
// and a second non-voter. Only the voter has a control store.
func TestEntryAutoTransferT10T22T30T68(t *testing.T) {
	r := newRig(t, 1)
	dir := r.enrollRole("book", "entry", ports(t, 1)[0])
	ready := func(s api.Status) bool {
		return s.Health["book"].Presence == "online" && s.Fleet["book"].StorageOps
	}
	st := r.wait("n0", ready)
	if !st.Fleet["book"].Ephemeral || st.Fleet.Live("book") || st.Health["book"].Readiness != "" || len(st.Gateways) != 1 {
		t.Fatal("entry acquired voting or execution privileges", st.Health, st.Gateways)
	}
	const ref = "corpus@1.0.0"
	path := dir + "/inbox/corpus"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"/sample", []byte("from-book\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := packages.Scan(path)
	if err != nil {
		t.Fatal(err)
	}
	digest, _, err := m.Identify()
	if err != nil {
		t.Fatal(err)
	}
	r.cli("network", "access", "book", "operator")
	r.cli("--dir", r.dir+"/book/client", "--via", "n0", "package", "import", path, ref, "--node", "book", "--expected-digest", digest)
	// An entry with no client privileges still serves an authorized transfer.
	r.cli("network", "access", "book", "none")
	catalog := func() control.Catalog {
		t.Helper()
		var c control.Catalog
		if err := r.client.Call(t.Context(), "n0", "/v1/storage", api.StorageAction{Kind: "storage"}, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	file := r.file("consume.toml", `name="consume"
[requires]
ram="1 GiB"
[requires.gpu]
vram="1 GiB"
[requires.package]
data={name="corpus",version="1.0.0"}
[commands]
start="cat inputs/data/sample"
`)
	var plan control.PreflightReport
	out := r.cli("--json", "check", "--details", file, "--auto-transfer")
	if json.Unmarshal([]byte(out), &plan) != nil || len(plan.Nodes) != 1 || plan.Nodes["n0"].Inputs["data"].Source != "book" || len(catalog().Transfers) != 0 {
		t.Fatal("expected one dry-run transfer source and no scheduled copies", out)
	}
	r.stop("book")
	r.wait("n0", func(s api.Status) bool { return s.Health["book"].Presence == "offline" })
	r.reject("package", "transfer", ref, "--to", "n0")
	id := strings.Fields(r.cli("submit", file, "--auto-transfer"))[0]
	r.wait("n0", func(s api.Status) bool { return s.Jobs[id] != nil && s.Plan.Waiting[id] != "" })
	if c := catalog(); len(c.Transfers) != 0 || c.Versions[ref].Replicas["book"].Availability != "unavailable" {
		t.Fatal("offline source selected or forgotten", c)
	}
	r.startDir("book", dir)
	st = r.wait("n0", func(s api.Status) bool { return ready(s) && s.Jobs[id].Result != "" })
	if j := st.Jobs[id]; j.Result != control.Succeeded || j.Latest().Node != "n0" || r.cli("logs", id) != "from-book\n" {
		t.Fatal("automatic transfer did not feed the compute node", j)
	}
	if c := catalog(); c.Versions[ref].Replicas["n0"].Origin != "auto" || len(c.Transfers) != 1 {
		t.Fatal(c)
	}
	r.cli("package", "prune", "--auto", "--node", "n0", "--apply")
	if c := catalog(); !c.Available(ref, "n0") {
		t.Fatal("entry counted as the protected copy during automatic cleanup")
	}

	var n config.Node
	if err := local.Read(dir+"/config.json", &n); err != nil {
		t.Fatal(err)
	}
	agent, err := api.WorkerClient(dir, n)
	if err != nil {
		t.Fatal(err)
	}
	session := st.Fleet["book"].Session
	var view struct{ State control.State }
	if err := agent.Call(t.Context(), "", "/v1/entry/view", session, &view); err != nil || len(view.State.Jobs) != 0 || len(view.State.Catalog.Transfers) != 0 {
		t.Fatal("unexpected state in storage-only view", err, view)
	}
	if err := agent.Call(t.Context(), "", "/v1/entry/view", "stale", new(any)); err == nil {
		t.Fatal("accepted a stale storage session")
	}
	for _, key := range []string{"Facts", "Evidence"} {
		if err := agent.Call(t.Context(), "", "/v1/entry/sync", map[string]any{"Session": session, key: nil}, new(any)); err == nil || !strings.Contains(err.Error(), "400") {
			t.Fatalf("accepted %s from a relay: %v", key, err)
		}
	}

	// With book first in stable source order, data goes directly from
	// Entry to Worker. The voter coordinates without relaying the bytes.
	worker := r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Fleet["rent"].StorageOps })
	var transfer control.Transfer
	if err := r.client.Call(t.Context(), "n0", "/v1/storage", api.StorageAction{Kind: "transfer", Ref: ref, Target: "rent"}, &transfer); err != nil || transfer.Source != "book" {
		t.Fatal(transfer, err)
	}
	r.wait("n0", func(api.Status) bool { return catalog().Transfers[transfer.ID].Done })
	if err := packages.Verify(worker+"/packages/objects/"+digest, digest); err != nil {
		t.Fatal(err, catalog().Transfers[transfer.ID])
	}
}
