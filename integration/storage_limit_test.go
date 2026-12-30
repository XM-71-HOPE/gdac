package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/packages"
)

func (r *rig) usage(id string) api.StorageUsage {
	r.t.Helper()
	var u api.StorageUsage
	raw := r.cli("--json", "node", "storage", id)
	if err := json.Unmarshal([]byte(raw), &u); err != nil || u.Node != id || u.Breakdown == nil || u.Endpoint != "" || strings.Contains(raw, r.dir) {
		r.t.Fatal(err, raw)
	}
	return u
}

func TestStorageLimitRoles(t *testing.T) {
	r := newRig(t, 1)
	path := r.dir + "/payload"
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	r.file("payload/file", strings.Repeat("b", 20))
	m, err := packages.Scan(path)
	if err != nil {
		t.Fatal(err)
	}
	dg, _, err := m.Identify()
	if err != nil {
		t.Fatal(err)
	}
	dir := r.dir + "/deployment/nodes/n0"
	for _, id := range []string{"n0", "rent", "book", "v"} {
		if id != "n0" {
			dir = r.enrollRole(id, map[string]string{"rent": "worker", "book": "entry", "v": "voter"}[id], ports(t, 1)[0])
			r.wait("n0", func(s api.Status) bool {
				return s.Health[id].Presence == "online" && (id == "v" || s.Fleet[id].StorageOps)
			})
		}
		before := r.usage(id)
		if before.Limit != nil || before.Free != before.Available || before.Over != 0 {
			t.Fatal(before)
		}
		if id == "book" {
			for _, level := range []string{"none", "viewer", "operator"} {
				if level != "none" {
					r.cli("network", "access", id, level)
				}
				args := []string{"--dir", r.dir + "/book/client", "--via", "n0", "node"}
				if level != "operator" {
					r.reject(append(args, "storage", id)...)
					r.reject(append(args, "storage-limit", id, "200GiB")...)
				} else {
					r.cli(append(args, "storage-limit", id, "200GiB")...)
					if got := r.cli(append(args, "storage", id)...); !strings.Contains(got, "200 GiB") {
						t.Fatal(got)
					}
				}
			}
		}
		r.cli("node", "roots", "add", path, "--dir", dir)
		limitArgs := []string{"--json", "--request-id", "cap-" + id, "node", "storage-limit", id, fmt.Sprint(before.Used + 10)}
		raw := r.cli(limitArgs...)
		var policy control.NodePolicy
		if err := json.Unmarshal([]byte(raw), &policy); err != nil || policy.StorageLimit == nil || *policy.StorageLimit != before.Used+10 || r.cli(limitArgs...) != raw {
			t.Fatal("policy replay", id, raw, err)
		}
		limitArgs[len(limitArgs)-1] = "unlimited"
		if msg := r.reject(limitArgs...); !strings.Contains(msg, "request_id_conflict") {
			t.Fatal("changed policy under the same request ID", id, msg)
		}
		r.cli("package", "link", path, "external@1.3.0-alpha.x", "--node", id, "--expected-digest", dg)
		importArgs := []string{"--json", "package", "import", path, "data@1.3.0-alpha.10", "--node", id, "--expected-digest", dg}
		var rejected struct{ Error struct{ Code string } }
		if got := r.reject(importArgs...); json.Unmarshal([]byte(got), &rejected) != nil || rejected.Error.Code != "storage_limit_exceeded" {
			t.Fatal(id, got)
		}
		if u := r.usage(id); u.Used != before.Used || u.Available != 10 {
			t.Fatal(id, before, u)
		}
		r.cli("node", "storage-limit", id, fmt.Sprint(before.Used+20))
		r.cli(importArgs...)
		r.cli("node", "storage-limit", id, fmt.Sprint(before.Used+10))
		importArgs[4] = "alias@1.0.0"
		r.cli(importArgs...)
		if id == "rent" {
			r.stop(id)
			r.wait("n0", func(s api.Status) bool { return s.Health[id].Presence == "offline" })
			r.reject("node", "storage", id)
			r.reject("node", "storage-limit", id, "unlimited")
			r.startDir(id, dir)
			r.wait("n0", func(s api.Status) bool { return s.Fleet[id].StorageOps })
		}
		if u := r.usage(id); u.Used != before.Used+20 || u.Available != 0 || u.Over != 10 || u.Breakdown["packages"] != 20 {
			t.Fatal(id, before, u)
		}
		r.cli("node", "storage-limit", id, "unlimited")
		if u := r.usage(id); u.Limit != nil || u.Over != 0 || u.Available != u.Free {
			t.Fatal(u)
		}
	}
}

func TestStorageLimitTransfersPrereleaseT87(t *testing.T) {
	r := newRig(t, 1)
	r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(st api.Status) bool { return st.Health["rent"].Readiness == "ready" })
	path := r.dir + "/deployment/nodes/n0/inbox/corpus"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	const ref = "corpus@1.3.0-alpha.10"
	const published = "result@2.0.0-rc.x"
	r.file("deployment/nodes/n0/inbox/corpus/a", strings.Repeat("A", 20))
	r.reject("package", "import", path, "corpus@1.*.0-alpha.*", "--node", "n0")
	r.cli("package", "import", path, ref, "--node", "n0")
	catalog := func() control.Catalog {
		t.Helper()
		var c control.Catalog
		if err := r.client.Call(t.Context(), "n0", "/v1/storage", api.StorageAction{Kind: "storage"}, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	base := r.usage("rent").Used
	r.cli("node", "storage-limit", "rent", fmt.Sprint(base+10))
	r.cli("package", "transfer", ref, "--to", "rent")
	r.wait("n0", func(api.Status) bool {
		for _, tr := range catalog().Transfers {
			if tr.Done {
				return true
			}
		}
		return false
	})
	spec := r.file("work.toml", `name="consume"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[requires.gpu]
vram="1 GiB"
[requires.package]
data={name="corpus",version="1.*.0-alpha.*"}
[commands]
start="mkdir -p outputs/result; cp inputs/data/a outputs/result/file"
`)
	var report control.PreflightReport
	raw := r.cli("--json", "check", spec, "--details", "--auto-transfer")
	if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Nodes["rent"].Inputs["data"].Version != "1.3.0-alpha.10" {
		t.Fatal(err, raw)
	}
	r.reject("submit", spec, "--publish", "result@2.0.0-*=result")
	id := strings.Fields(r.cli("submit", spec, "--auto-transfer", "--publish", published+"=result"))[0]
	r.wait("n0", func(st api.Status) bool { return st.Jobs[id].Rejected["rent"] != "" })
	c := catalog()
	if len(c.Transfers) != 2 || c.Available(ref, "rent") || r.usage("rent").Used != base {
		t.Fatal(c)
	}
	for _, tr := range c.Transfers {
		if tr.ErrorCode != "storage_limit_exceeded" {
			t.Fatalf("%+v", tr)
		}
	}
	if out := r.cli("--json", "package", "inspect", ref); strings.Count(out, "storage_limit_exceeded") != 2 {
		t.Fatal(out)
	}
	r.cli("node", "storage-limit", "rent", fmt.Sprint(base+20))
	r.cli("retry", id)
	st := r.wait("n0", func(st api.Status) bool { return st.Jobs[id].Publications[published].Status == control.Published })
	if st.Jobs[id].Result != control.Succeeded || st.Jobs[id].Inputs["data"].Version != "1.3.0-alpha.10" {
		t.Fatal(st.Jobs[id])
	}
	if u := r.usage("rent"); u.Over < 20 || u.Breakdown["outputs"] != 20 || u.Breakdown["packages"] != 20 {
		t.Fatal(u)
	}
}
