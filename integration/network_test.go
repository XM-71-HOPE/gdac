package integration

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
)

func (r *rig) reject(args ...string) string {
	r.t.Helper()
	cmd := exec.Command(r.dir+"/gdac", args...)
	cmd.Env = append(os.Environ(), "GDAC_HOME="+r.dir+"/deployment/client", "GORACE=halt_on_error=1 atexit_sleep_ms=0")
	b, err := cmd.CombinedOutput()
	if err == nil || strings.Contains(string(b), "DATA RACE") {
		r.t.Fatalf("%v should fail cleanly: %s", args, b)
	}
	return string(b)
}

func TestLiveEnrollment(t *testing.T) {
	r := newRig(t, 1)
	root := r.dir + "/deployment"
	file := r.file("train.toml", `name="train"
[requires]
ram="1 GiB"
[requires.node]
id="n0"
[requires.gpu]
vram="1 GiB"
[commands]
start="for i in $(seq 1200); do test -f outputs/end && exit 0; sleep 0.05; done; exit 1"
`)
	original := strings.Fields(r.cli("submit", file))[0]
	r.wait("n0", func(s api.Status) bool { return s.Jobs[original].Status() == "running" })
	if msg := r.reject("--json", "--request-id", "collision", "submit", file); !strings.Contains(msg, `"code":"name_conflict"`) || !strings.Contains(msg, `"request_id":"collision"`) {
		t.Fatal("lost conflict diagnostic", msg)
	}
	for k, port := range ports(t, 3) {
		id := fmt.Sprintf("added%d", k)
		dest := r.dir + "/" + id
		invite := dest + ".invite"
		args := []string{"network", "invite", "--dir", root, "--id", id, "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--out", invite}
		if k == 2 {
			args = append(args, "--entry-only")
		} else {
			args = append(args, "--role", "compute", "--trust-voter", "--virtual", "16GiB")
		}
		t.Log(r.cli(args...))
		if k == 0 {
			r.cli("init", "--join", "--dir", dest)
		}
		t.Log(r.cli("network", "join", "--dir", dest, invite))
		if k == 0 {
			msg := r.reject("network", "join", "--dir", dest+"-second", invite)
			if !strings.Contains(msg, "already claimed") {
				t.Fatal(msg)
			}
		}
		r.startDir(id, dest+"/nodes/"+id)
		r.wait("n0", func(s api.Status) bool {
			return len(s.Fleet) == k+2 && (k == 2 || s.Fleet[id].Hardware.Unavailable == "")
		})
		t.Log(r.cli("network", "list"))
	}
	// An operator connected via the entry node may edit a compute member,
	// but cannot turn the entry node itself into a compute machine.
	r.reject("node", "sharing", "added2", "on")
	r.cli("--via", "added2", "node", "labels", "added1", "training,local")
	if got := r.cli("--via", "n0", "node", "inspect", "added1"); !strings.Contains(got, "training, local") {
		t.Fatal(got)
	}
	if msg := r.reject("network", "remove", "n0"); !strings.Contains(msg, "owns job") {
		t.Fatal(msg)
	}
	if err := os.WriteFile(root+"/nodes/n0/work/outputs/"+original+"/end", nil, 0600); err != nil {
		t.Fatal(err)
	}
	r.wait("added0", func(s api.Status) bool {
		j := s.Jobs[original]
		return j.Result == control.Succeeded && j.Allocation == nil && len(j.Attempts) == 1
	})
	// Reopen the CLI after the sole original endpoint disappears.
	r.stop("n0")
	r.wait("added0", func(s api.Status) bool { return s.Leader != "" && s.Leader != "n0" })
	newJob := r.file("added.toml", `[requires]
ram="1 GiB"
[requires.node]
id="added1"
labels=["training"]
[requires.gpu]
vram="1 GiB"
[commands]
start="echo enrolled"
`)
	id := strings.Fields(r.cli("submit", "--name", "train", newJob, "--require", original[:9]+":success"))[0]
	r.wait("added2", func(s api.Status) bool { return s.Jobs[id].Result == control.Succeeded && s.Jobs[id].Allocation == nil })
	if got := r.cli("logs", id[:8]); got != "enrolled\n" {
		t.Fatal(got)
	}
	r.cli("network", "leave", "--dir", r.dir+"/added2/nodes/added2")
	r.cli("network", "access", "added0", "admin")
	otherDir := r.dir + "/added0/client"
	r.cli("--dir", otherDir, "network", "remove", "n0")
	var err error
	r.client, err = api.Open(otherDir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for !strings.Contains(r.cli("--dir", otherDir, "network", "list"), "n0  compute  removed") {
		if time.Now().After(deadline) {
			t.Fatal("member not removed")
		}
		time.Sleep(200 * time.Millisecond)
	}
	r.wait("added0", func(s api.Status) bool { return len(s.Fleet) == 2 })
	// Authority custody is portable, independent of granting a client Admin.
	// No private key from the original device follows the administrator.
	replacement := r.dir + "/added0"
	next := []string{"--dir", otherDir, "network", "invite", "--id", "newbook", "--host", "127.0.0.1", "--port", fmt.Sprint(ports(t, 1)[0]), "--out", r.dir + "/newbook.invite", "--access", "viewer"}
	if msg := r.reject(next...); !strings.Contains(msg, "signing authority unavailable") {
		t.Fatal(msg)
	}
	if err := os.Rename(root+"/offline", replacement+"/offline"); err != nil {
		t.Fatal(err)
	}
	r.cli(next...)
	r.cli("network", "join", "--dir", r.dir+"/newbook", r.dir+"/newbook.invite")
	r.cli("--dir", r.dir+"/newbook/client", "status")
	r.cli("network", "revoke", "--dir", replacement, "n0")
	r.cli("network", "revoke", "--dir", replacement, "added2")
	r.cli("network", "revoke", "--dir", replacement, "newbook")
	r.reject("--dir", r.dir+"/newbook/client", "--via", "added0", "status")
}

func TestManualService(t *testing.T) {
	r := newRig(t, 1)
	root := r.dir + "/local"
	// Use a separate default root and explicitly drop inherited client settings.
	t.Setenv("GDAC_ROOT", root)
	t.Setenv("GDAC_NODE_DIR", "")
	t.Setenv("GDAC_HOME", "")
	cli := func(args ...string) string {
		t.Helper()
		c := exec.Command(r.dir+"/gdac", args...)
		c.Env = append(os.Environ(), "GORACE=halt_on_error=1 atexit_sleep_ms=0")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	cli("init", "--virtual", "4GiB", "--port", fmt.Sprint(ports(t, 1)[0]))
	t.Cleanup(func() {
		_ = exec.Command(r.dir+"/gdac", "stop", "--dir", root+"/nodes/local").Run()
		if data, _ := os.ReadFile(root + "/nodes/local/daemon.log"); strings.Contains(string(data), "DATA RACE") {
			t.Fatal(string(data))
		}
	})
	cli("start")
	if status := cli("status"); !strings.Contains(status, "local") {
		t.Fatal(status)
	}
	r.reject("start", "--dir", root+"/nodes/local")
	cli("stop")
	if out, err := exec.Command(r.dir+"/gdac", "status").CombinedOutput(); err == nil {
		t.Fatal("status after stop", string(out))
	}
	// A normal shutdown must give up the leased registration before exit.
	if msg := cli("start"); strings.Contains(msg, "waiting for network") {
		t.Fatal(msg)
	}
	cli("status")
	cli("stop")
}

func TestNodePolicyRestart(t *testing.T) {
	r := newRig(t, 1)
	r.cli("node", "sharing", "n0", "off")
	r.cli("node", "backfill", "n0", "on")
	r.cli("node", "auto-transfer", "n0", "off")
	r.cli("node", "labels", "n0", "lab,training")
	r.reject("node", "labels", "n0", "training,training")
	r.reject("node", "sharing", "n0", "maybe")
	r.stop("n0")
	r.start("n0")
	s := r.wait("n0", func(s api.Status) bool {
		return s.Leader == "n0" && s.Fleet.Live("n0")
	})
	n := s.Fleet["n0"]
	if n.Policy == nil || n.Policy.Revision != 4 || !n.DeclineAuto || n.Hardware.Concurrent || !n.Hardware.Backfill || strings.Join(n.Hardware.Labels, ",") != "lab,training" {
		t.Fatalf("wrong settings after restart: %+v", n)
	}
	r.cli("node", "labels", "n0", "")
	if got := r.cli("node", "inspect", "n0"); !strings.Contains(got, "Labels []") {
		t.Fatal(got)
	}
}
