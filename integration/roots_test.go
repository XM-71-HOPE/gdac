package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
)

func TestPackageRoots(t *testing.T) {
	r := newRig(t, 1)
	dir := r.dir + "/deployment/nodes/n0"
	data := r.dir + "/data"
	if err := os.MkdirAll(data+"/group", 0700); err != nil {
		t.Fatal(err)
	}
	r.file("data/group/value", "hello")
	if err := os.Symlink(dir, data+"/alias"); err != nil {
		t.Fatal(err)
	}
	list := func(id string) api.Roots {
		t.Helper()
		var got api.Roots
		raw := r.cli("--json", "node", "roots", "list", "--node", id)
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Node != id || got.Roots == nil || got.Endpoint != "" {
			t.Fatal(raw, err)
		}
		return got
	}
	const ref = "linked@1.0.0"
	for _, id := range []string{"n0", "rent", "book", "v"} {
		if id != "n0" {
			dir = r.enrollRole(id, map[string]string{"rent": "worker", "book": "entry", "v": "voter"}[id], ports(t, 1)[0])
			r.wait("n0", func(s api.Status) bool { return s.Health[id].Presence == "online" })
		}
		initial := list(id)
		if len(initial.Roots) != 1 || initial.Roots[0].Path != dir+"/inbox" || initial.Roots[0].Source != "inbox" {
			t.Fatal(initial)
		}
		if id == "book" {
			for _, level := range []string{"none", "viewer", "operator"} {
				if level != "none" {
					r.cli("network", "access", "book", level)
				}
				args := []string{"--dir", r.dir + "/book/client", "--via", "n0", "node", "roots", "list", "--node", "book"}
				if level == "operator" {
					if !strings.Contains(r.cli(args...), dir+"/inbox") {
						t.Fatal("missing root")
					}
				} else if strings.Contains(r.reject(args...), dir+"/inbox") {
					t.Fatal("exposed paths")
				}
			}
		}
		change := func(kind, path string, extra ...string) []string {
			return append([]string{"node", "roots", kind, path, "--dir", dir}, extra...)
		}
		for _, path := range []string{dir, dir + "/api", r.dir, data + "/alias"} {
			r.reject(change("add", path)...)
		}
		r.cli(change("add", data)...)
		r.cli(change("add", data+"/group")...)
		if !list(id).Roots.Has(data) {
			t.Fatal("missing live root")
		}
		r.cli("package", "link", data+"/group", ref, "--node", id)
		r.cli("package", "import", data+"/group", "copied@1.0.0", "--node", id)
		if got := r.cli(change("remove", data)...); !strings.Contains(got, "(0)") {
			t.Fatal(got)
		}
		if got := r.reject(change("remove", data+"/group")...); !strings.Contains(got, "(1)") || !strings.Contains(got, ref) {
			t.Fatal(got)
		}
		r.cli("package", "verify", ref, "--node", id)
		r.cli(change("remove", data+"/group", "--force")...)
		r.reject("package", "verify", ref, "--node", id)
		r.reject("package", "export", ref, r.dir+"/denied", "--node", id)
		if _, err := os.Stat(data + "/group/value"); err != nil {
			t.Fatal(err)
		}
		r.cli("package", "verify", "copied@1.0.0", "--node", id)
		r.cli(change("remove", dir+"/inbox")...)
		if got := list(id); len(got.Roots) != 0 {
			t.Fatal(got)
		}
		if id == "rent" {
			r.stop(id)
			r.reject("node", "roots", "list", "--node", id)
			r.wait("n0", func(s api.Status) bool { return s.Health[id].Presence == "offline" })
			r.startDir(id, dir)
			r.wait("n0", func(s api.Status) bool { return s.Fleet[id].StorageOps })
			if got := list(id); len(got.Roots) != 0 {
				t.Fatal("restored empty ACL", got)
			}
		}
		r.cli(change("add", data)...)
		r.reject("package", "export", ref, r.dir+"/denied", "--node", id)
		if got := list(id); len(got.Roots) != 1 || !got.Roots.Has(data) {
			t.Fatal(got)
		}
		if id == "n0" {
			r.file("data/group/value", "new content")
			r.reject("package", "verify", ref, "--node", id)
			r.file("data/group/value", "hello")
		}
		r.cli("package", "verify", ref, "--node", id)
		if id == "book" {
			r.stop(id)
			r.wait("n0", func(s api.Status) bool { return s.Health[id].Presence == "offline" })
			if msg := r.reject(change("remove", data, "--force")...); !strings.Contains(msg, "cannot confirm impact") {
				t.Fatal(msg)
			}
		}
	}
}
