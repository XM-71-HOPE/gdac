package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/packages"
)

func TestWorkerStorageT07T14T22T30T68(t *testing.T) {
	testRemoteStorage(t, "worker")
}

func TestEntryStorageT07T14T22T30T68(t *testing.T) {
	testRemoteStorage(t, "entry")
}

func testRemoteStorage(t *testing.T, role string) {
	r := newRig(t, 1)
	dir := r.enrollRole("rent", role, ports(t, 1)[0])
	r.wait("n0", func(s api.Status) bool { return s.Fleet["rent"].StorageOps })
	const ref = "books@1.0.0"
	path := dir + "/inbox/source"
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(data string) {
		if err := os.WriteFile(path+"/value", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	manifest, err := packages.Scan(path)
	if err != nil {
		t.Fatal(err)
	}
	digest, size, err := manifest.Identify()
	if err != nil {
		t.Fatal(err)
	}
	obj := dir + "/packages/objects/" + digest
	catalog := func() control.Catalog {
		t.Helper()
		var c control.Catalog
		if err := r.client.Call(t.Context(), "n0", "/v1/storage", api.StorageAction{Kind: "storage"}, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	r.reject("--via", "rent", "package", "import", path, ref, "--node", "rent")
	msg := r.reject("--json", "--via", "n0", "package", "import", path, ref, "--node", "rent")
	var failure struct {
		Error struct {
			Code    string
			Details api.Publication
		}
	}
	if json.Unmarshal([]byte(msg), &failure) != nil || failure.Error.Code != api.ConfirmationRequired || failure.Error.Details != (api.Publication{Ref: ref, Node: "rent", Size: size, Digest: digest}) {
		t.Fatal(msg)
	}
	if _, err := os.Stat(obj); !os.IsNotExist(err) || catalog().Versions[ref] != nil {
		t.Fatal("scan published data", err)
	}
	write("changed")
	r.reject("package", "import", path, ref, "--node", "rent", "--expected-digest", digest)
	if catalog().Versions[ref] != nil {
		t.Fatal("published changed contents")
	}
	write("first")
	r.cli("package", "import", path, ref, "--node", "rent", "--expected-digest", digest)
	if err := packages.Verify(obj, digest); err != nil {
		t.Fatal(err)
	}
	r.cli("package", "verify", ref, "--node", "rent")
	r.reject("package", "rm", ref, "--node", "rent")
	r.cli("package", "transfer", ref, "--to", "n0")
	deadline := time.Now().Add(15 * time.Second)
	for c := catalog(); !c.Available(ref, "n0"); c = catalog() {
		if time.Now().After(deadline) {
			t.Fatal("copy from remote node failed")
		}
		time.Sleep(150 * time.Millisecond)
	}
	r.cli("package", "verify", ref, "--node", "n0")
	r.reject("package", "rm", ref, "--node", "n0")
	r.cli("--via", "n0", "package", "pin", ref, "--node", "rent")
	if got := r.reject("package", "rm", ref, "--node", "rent"); !strings.Contains(got, "pinned") {
		t.Fatal(got)
	}
	r.cli("package", "unpin", ref, "--node", "rent")
	if got := r.cli("package", "prune", ref, "--dry-run", "--node", "rent"); !strings.Contains(got, "eligible") {
		t.Fatal(got)
	}
	if err := packages.Verify(obj, digest); err != nil {
		t.Fatal(err)
	}
	r.cli("--via", "n0", "package", "rm", ref, "--node", "rent")
	if _, err := os.Stat(obj); !os.IsNotExist(err) {
		t.Fatal("object still present", err)
	}
	r.cli("package", "link", path, ref, "--node", "rent")
	write("new contents")
	r.reject("package", "verify", ref, "--node", "rent")
	r.reject("package", "link", path, ref, "--node", "rent")
	c := catalog()
	if c.Available(ref, "rent") || !c.Available(ref, "n0") || c.Versions[ref].Digest != digest {
		t.Fatal("unexpected catalog after drift", c)
	}
	r.cli("package", "unlink", ref, "--node", "rent")
	if b, err := os.ReadFile(path + "/value"); err != nil || string(b) != "new contents" {
		t.Fatal(err, string(b))
	}
	r.cli("package", "transfer", ref, "--to", "rent")
	deadline = time.Now().Add(15 * time.Second)
	for c := catalog(); !c.Available(ref, "rent"); c = catalog() {
		if time.Now().After(deadline) {
			t.Fatal("copy back to remote node failed")
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err := os.WriteFile(obj+"/value", []byte("remote drift"), 0600); err != nil {
		t.Fatal(err)
	}
	r.reject("package", "verify", ref, "--node", "rent")
	if c := catalog(); c.Versions[ref].Replicas["rent"].Integrity != packages.Corrupted {
		t.Fatal(c)
	}
	r.cli("package", "forget", ref, "--node", "rent")
	if c := catalog(); len(c.Versions[ref].Replicas) != 1 || !c.Available(ref, "n0") {
		t.Fatal(c)
	}
	if b, err := os.ReadFile(obj + "/value"); err != nil || string(b) != "remote drift" {
		t.Fatal(err, string(b))
	}
	if role == "entry" {
		r.reject("node", "gc", "rent", "--apply")
		return
	}
	r.cli("node", "gc", "rent")
	r.cli("--via", "n0", "node", "gc", "rent", "--apply")
}
