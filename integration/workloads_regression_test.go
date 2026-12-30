package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/local"
	"gdac/internal/runtime"
)

func TestWorkerGCPagesT82(t *testing.T) {
	r := newRig(t, 1)
	dir := r.enrollRole("rent", "worker", ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Health["rent"].Readiness == "ready" })
	r.cli("node", "auto-gc", "rent", "off")
	file := r.file("done.toml", `name="done"
[requires]
ram="1 GiB"
[requires.node]
id="rent"
[commands]
start="true"
`)
	id := strings.Fields(r.cli("submit", file))[0]
	st := r.wait("n0", func(s api.Status) bool {
		j := s.Jobs[id]
		return j.Result == control.Succeeded && j.Latest().Released && j.Allocation == nil
	})
	inst := st.Jobs[id].Instance
	r.cli("node", "gc", "rent", "--pin", inst)
	const count = 2700
	for n := range count {
		i := runtime.Instance{ID: fmt.Sprintf("env%057d", n), Job: id}
		d := filepath.Join(dir, "work", "instances", i.ID)
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		if err := local.Write(d+"/instance", i); err != nil {
			t.Fatal(err)
		}
	}
	var rows []api.Cleanup
	if err := json.Unmarshal([]byte(r.cli("--json", "node", "gc", "rent", "--apply")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != count+1 {
		t.Fatal(len(rows))
	}
	for n, row := range rows {
		if n > 0 && rows[n-1].Ref >= row.Ref {
			t.Fatal("bad cursor", row)
		}
		if row.Ref == inst && row.Reason != "pinned" || row.Ref != inst && row.Reason != "removed instance" {
			t.Fatal(row)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "work", "instances")); err != nil || len(entries) != 1 || entries[0].Name() != inst {
		t.Fatal("unexpected remaining instances", len(entries), err)
	}
}
func TestExportJobSubtreeT83(t *testing.T) {
	r := newRig(t, 1)
	file := r.file("subtree.toml", `name="scoped-export"
[requires]
ram="1 GiB"
[commands]
start="mkdir -p outputs/good/sub; echo ok >outputs/good/sub/file; ln -s good outputs/bad"
`)
	id := strings.Fields(r.cli("submit", file))[0]
	r.wait("n0", func(s api.Status) bool {
		j := s.Jobs[id]
		return j.Result != "" && j.Latest() != nil && j.Latest().Released
	})
	r.reject("job", "export", id, r.dir+"/full")
	r.reject("job", "export", id, r.dir+"/bad", "--path", "bad/sub")
	r.cli("job", "export", id, r.dir+"/export", "--path", "good/sub")
	if b, err := os.ReadFile(r.dir + "/export/file"); err != nil || string(b) != "ok\n" {
		t.Fatal(err, string(b))
	}
}
