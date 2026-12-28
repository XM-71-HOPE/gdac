package integration

import (
	"crypto/rand"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/local"
)

func TestDeviceAccessT71T72(t *testing.T) {
	r := newRig(t, 1)
	dir := r.dir + "/book"
	ps := ports(t, 2)
	invite := []string{"network", "invite", "--id", "book", "--host", "127.0.0.1", "--port", fmt.Sprint(ps[0]), "--out", dir + ".invite"}
	if msg := r.reject(append(invite, "--role", "compute")...); !strings.Contains(msg, "--trust-voter") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(dir + ".invite"); !os.IsNotExist(err) {
		t.Fatal("created file without confirmation")
	}
	r.cli(invite...)
	r.cli("network", "join", "--dir", dir, dir+".invite")
	var n config.Node
	if err := local.Read(dir+"/nodes/book/config.json", &n); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/nodes/book/control"); !os.IsNotExist(err) || n.Token != "" || n.Directory != nil || len(n.Members) != 0 || n.Kind() != cluster.Entry || len(n.Endpoints) != 1 || n.Endpoints["n0"] == "" {
		t.Fatal("entry acquired control privileges")
	}
	r.startDir("book", dir+"/nodes/book")
	r.wait("n0", func(s api.Status) bool {
		return s.Fleet["book"].Session != "" && len(s.Gateways) == 1 && s.Leader == "n0"
	})
	c, err := api.Open(dir + "/client")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	denied := func(endpoint, path string, body any) {
		t.Helper()
		if err := c.Call(ctx, endpoint, path, body, new(any)); err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("%s via %s: expected 403, got %v", path, endpoint, err)
		}
	}
	denied("", "/v1/status", nil)
	r.cli("network", "access", "book", "viewer")
	for _, via := range []string{"", "book"} {
		var st api.Status
		if err := c.Call(ctx, via, "/v1/status", nil, &st); err != nil || st.Leader != "n0" || st.Access != cluster.Viewer {
			t.Fatalf("status via %s: %v", via, err)
		}
		denied(via, "/v1/actions", control.Action{Kind: "submit"})
		denied(via, "/v1/access", config.ChangeAccess{Node: "book", Access: cluster.Admin})
		denied(via, "/v1/remove", "n0")
		denied(via, "/v1/forget", "n0")
	}
	// A new CLI process should reach the entry even after direct voter
	// connectivity is lost. Only the test client's dial port is changed.
	// The relay still connects to the real voter and validates its identity.
	unreachable := func() {
		if err := local.Write(dir+"/client/endpoints.json", map[string]string{"n0": "https://127.0.0.1:0"}); err != nil {
			t.Fatal(err)
		}
	}
	view := []string{"--dir", dir + "/client", "--via", "book"}
	unreachable()
	if msg := r.reject(append(view, "node", "sharing", "n0", "off")...); !strings.Contains(msg, "403") {
		t.Fatal("lost voting-side access check", msg)
	}
	unreachable()
	if msg := r.cli(append(view, "node", "inspect", "book")...); !strings.Contains(msg, "Access") || !strings.Contains(msg, "viewer") {
		t.Fatal(msg)
	}
	unreachable()
	if msg := r.cli("--json", "--dir", dir+"/client", "--via", "book", "node", "inspect", "book"); !strings.Contains(msg, `"access": "viewer"`) {
		t.Fatal(msg)
	}
	unreachable()
	if msg := r.cli(append(view, "network", "list")...); !strings.Contains(msg, "book  entry  active  viewer") {
		t.Fatal(msg)
	}
	unreachable()
	viaEntry := r.cli(append(view, "--json", "package", "list", "--node", "n0")...)
	if direct := r.cli("--json", "--via", "n0", "package", "list", "--node", "n0"); direct != viaEntry {
		t.Fatal("catalog changed with endpoint", direct, viaEntry)
	}
	unreachable()
	if msg := r.reject(append(view, "network", "access", "book", "operator")...); !strings.Contains(msg, "403") {
		t.Fatal(msg)
	}
	if err := local.Write(dir+"/client/endpoints.json", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	denied("", "/v1/invite", config.InviteRequest{})
	denied("", "/v1/storage", api.StorageAction{Kind: "gc", Apply: true})
	denied("", "/v1/storage", api.StorageAction{Kind: "transfer", Target: "book", Ref: "data@1.0.0"})
	denied("", "/v1/storage", api.StorageAction{Kind: "import", Target: "book", Path: "/inbox/data", Ref: "data@1.0.0"})
	denied("", "/v1/storage", api.StorageAction{Kind: "forget", Target: "n0", Broken: true, Apply: true})
	denied("", "/v1/storage", api.StorageAction{Kind: "link", Target: "rent", Path: "/inbox/data", Ref: "data@1.0.0"})
	denied("", "/v1/logs/test?offset=0", nil)
	denied("", "/v1/outputs/test", nil)
	if err := c.Call(ctx, "", "/v1/storage", api.StorageAction{Kind: "storage"}, new(control.Catalog)); err != nil {
		t.Fatal(err)
	}
	agent, err := api.WorkerClient(dir+"/nodes/book", n)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/worker/poll", "/v1/access", "/v1/actions"} {
		if err = agent.Call(ctx, "", path, struct{}{}, new(any)); err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("wrong credential at %s: %v", path, err)
		}
	}
	r.cli("network", "access", "book", "operator")
	denied("", "/v1/access", config.ChangeAccess{Node: "book", Access: cluster.Admin})
	denied("", "/v1/invite", config.InviteRequest{})
	denied("", "/v1/remove", "n0")
	denied("", "/v1/forget", "n0")
	r.reject("--dir", dir+"/client", "network", "invite", "--id", "unapproved", "--host", "127.0.0.1", "--port", fmt.Sprint(ps[1]), "--out", r.dir+"/unapproved.invite")
	if got := r.reject("node", "gc", "book"); !strings.Contains(got, "entry nodes have no job environments") {
		t.Fatal(got)
	}
	file := r.file("job.toml", "name='training'\n[requires]\nram='1GiB'\n[requires.gpu]\nvram='1GiB'\n[commands]\nstart='echo ok'\n")
	id := strings.Fields(r.cli("--dir", dir+"/client", "--via", "book", "submit", file))[0]
	r.wait("n0", func(st api.Status) bool { return st.Jobs[id] != nil && st.Jobs[id].Result == control.Succeeded })
	r.cli("network", "access", "book", "admin")
	r.cli("--dir", dir+"/client", "network", "invite", "--id", "pending", "--host", "127.0.0.1", "--port", fmt.Sprint(ps[1]), "--out", r.dir+"/pending.invite")
	r.cli("network", "access", "book", "viewer")
	var viewer api.Status
	if err := c.Call(ctx, "", "/v1/status", nil, &viewer); err != nil || viewer.Jobs[id] == nil || viewer.Jobs[id].Spec.Commands.Start != "[redacted]" {
		t.Fatal("viewer received job command or lost visibility", err)
	}
	if msg := r.reject(append(view, "template", "save", id, "copy")...); !strings.Contains(msg, "operator access required") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(dir + "/client/templates/copy.toml"); !os.IsNotExist(err) {
		t.Fatal("saved a template with redacted commands")
	}
	denied("", "/v1/actions", control.Action{Kind: "cancel", Job: id})
	denied("", "/v1/access", config.ChangeAccess{Node: "book", Access: cluster.Admin})
	r.reject("network", "join", "--dir", r.dir+"/pending", r.dir+"/pending.invite")
	r.cli("network", "access", "book", "none")
	denied("", "/v1/status", nil)
	r.cli("network", "remove", "book")
	denied("", "/v1/recover", config.Recovery{})
}

func TestRecoveryRotationT73(t *testing.T) {
	r := newRig(t, 1)
	home := r.dir + "/deployment"
	code, err := os.ReadFile(home + "/recovery.code")
	if err != nil {
		t.Fatal(err)
	}
	ps := ports(t, 2)
	for i, id := range []string{"one", "two"} {
		r.enrollRole(id, "entry", ps[i])
	}
	type attempt struct {
		id  string
		err error
	}
	promoted := make(chan attempt, 2)
	for _, id := range []string{"one", "two"} {
		c, err := api.Open(r.dir + "/" + id + "/client")
		if err != nil {
			t.Fatal(err)
		}
		next, err := config.NewRecovery(r.dir + "/" + id + ".code")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			req := config.Recovery{Code: strings.TrimSpace(string(code)), NextHash: config.Fingerprint([]byte(next))}
			promoted <- attempt{id, c.Call(t.Context(), "", "/v1/recover", req, new(map[string]cluster.Participant))}
		}()
	}
	a, b := <-promoted, <-promoted
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || b.err == nil || !strings.Contains(b.err.Error(), "already used") {
		t.Fatalf("expected one winner: %v, %v", a.err, b.err)
	}
	r.stop("n0")
	r.start("n0")
	r.wait("n0", func(s api.Status) bool { return s.Leader == "n0" })
	if got := r.cli("--dir", r.dir+"/"+a.id+"/client", "network", "list"); !strings.Contains(got, "n0  compute  active  admin") {
		t.Fatal(got)
	}
	r.reject("--dir", r.dir+"/"+b.id+"/client", "network", "list")
	r.cli("--dir", r.dir+"/"+b.id+"/client", "network", "recover", "--file", r.dir+"/"+a.id+".code", "--out", r.dir+"/replacement.code")
	if fi, err := os.Stat(r.dir + "/replacement.code"); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("unsafe replacement code")
	}
	if got := r.cli("network", "list"); strings.Count(got, "active  admin") != 3 {
		t.Fatal(got)
	}
	r.cli("network", "access", a.id, "none")
	r.reject("--dir", r.dir+"/"+a.id+"/client", "network", "recover", "--file", home+"/recovery.code", "--out", r.dir+"/unused.code")
}

func TestWorkerReadAccessT72(t *testing.T) {
	r := newRig(t, 1)
	ps := ports(t, 2)
	r.enrollRole("rental", "worker", ps[0])
	r.enrollRole("observer", "entry", ps[1])
	r.wait("n0", func(s api.Status) bool { return s.Fleet.Live("rental") })
	r.cli("network", "access", "observer", "viewer")
	c, err := api.Open(r.dir + "/observer/client")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/logs/unknown?offset=0", "/v1/outputs/unknown"} {
		if err = c.Call(t.Context(), "rental", path, nil, new(any)); err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("worker did not enforce access: %v", err)
		}
	}
	req := config.InviteRequest{Machine: config.Machine{ID: "other", Host: "127.0.0.1", Role: cluster.Compute, Port: 9870}, Lifetime: time.Hour}
	if err = r.client.Call(t.Context(), "", "/v1/invite", req, new(config.Invitation)); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatal("missing trust flag accepted", err)
	}
}

func TestInvitationDeliveryT75(t *testing.T) {
	r := newRig(t, 1)
	ps := ports(t, 2)
	args := func(id string, port int, file string) []string {
		return []string{"network", "invite", "--id", id, "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--out", r.dir + "/" + file}
	}
	r.reject(args("badpath", ps[0], "missing/book.invite")...)
	r.file("already", "original")
	r.reject(args("badpath", ps[0], "already")...)
	if got := r.cli("network", "list"); strings.Contains(got, "badpath") {
		t.Fatal("unwritable output reserved an ID", got)
	}
	if data, err := os.ReadFile(r.dir + "/already"); err != nil || string(data) != "original" {
		t.Fatal("replaced an existing output")
	}
	r.cli(args("badpath", ps[0], "new.invite")...)

	// Simulate losing the response after registration. The admin has only
	// the durable local retry key and the original command arguments.
	key := make([]byte, 32)
	rand.Read(key)
	path := r.file("deployment/client/.invite-retry.pending", string(key))
	req := config.InviteRequest{Machine: config.Machine{ID: "retry", Host: "127.0.0.1", Port: ps[1], Role: cluster.Entry, Access: cluster.None}, Lifetime: 30 * time.Minute, RetryKey: key}
	var first config.Invitation
	if err := r.client.Call(t.Context(), "", "/v1/invite", req, &first); err != nil {
		t.Fatal(err)
	}
	r.reject(append(args("retry", ps[1], "wrong.invite"), "--access", "admin")...)
	if _, err := os.Stat(r.dir + "/wrong.invite"); !os.IsNotExist(err) {
		t.Fatal("retained failed output")
	}
	r.stop("n0")
	r.start("n0")
	r.wait("n0", func(s api.Status) bool { return s.Leader == "n0" })
	r.cli(args("retry", ps[1], "retry.invite")...)
	var restored config.Invitation
	if err := local.Read(r.dir+"/retry.invite", &restored); err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatal("did not restore the same invitation", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("retry key retained")
	}
	r.cli("network", "join", "--dir", r.dir+"/retry", r.dir+"/retry.invite")
	if err := r.client.Call(t.Context(), "", "/v1/invite", req, new(config.Invitation)); err == nil {
		t.Fatal("recovered a claimed invitation")
	}
	r.cli("network", "remove", "retry")
	if err := r.client.Call(t.Context(), "", "/v1/invite", req, new(config.Invitation)); err == nil {
		t.Fatal("recovered a removed identity")
	}
}
