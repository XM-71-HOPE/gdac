package integration

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/identity"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// T76: exercise the public CLI and real TLS listeners, including a full
// restart with persisted etcd membership. The host resolver supplies localhost.
func TestHostnameEnrollmentT76(t *testing.T) {
	r := newRig(t, 1)
	r.stop("n0")
	root := r.dir + "/fresh"
	ps := ports(t, 4)
	r.cli("init", "--dir", root, "--id", "desk", "--my-host", "localhost", "--virtual", "4GiB", "--port", fmt.Sprint(ps[0]))
	var err error
	r.client, err = api.Open(root + "/client")
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{"desk": root + "/nodes/desk"}
	r.startDir("desk", dirs["desk"])
	r.wait("desk", func(s api.Status) bool { return s.Leader == "desk" })

	for k, id := range []string{"book", "nas", "compute"} {
		dir := r.dir + "/" + id
		role := []string{"entry", "voter", "compute"}[k]
		args := []string{"--dir", root + "/client", "network", "invite", "--id", id, "--role", role, "--port", fmt.Sprint(ps[k+1]), "--access", "viewer"}
		if k != 0 {
			args = append(args, "--trust-voter")
		}
		if k == 2 {
			args = append(args, "--virtual", "4GiB")
		}
		cmd := exec.Command(r.dir+"/gdac", args...)
		cmd.Dir = r.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("invite: %v %s", err, out)
		}
		invite := dir + ".invite"
		state := r.wait("desk", func(s api.Status) bool { return s.Members[id].Phase == cluster.Invited })
		if p := state.Members[id]; p.API != "" || p.Compute != nil || string(p.Kind()) != role {
			t.Fatal("reserved an address or changed the invited role", p)
		}
		if got := r.reject("network", "join", "--dir", dir, invite); !strings.Contains(got, "--my-host") {
			t.Fatal(got)
		}
		if k == 0 {
			r.cli("init", "--dir", dir, "--join", "--my-host", "localhost")
			r.cli("network", "join", invite, "--dir", dir, "--try-connect", "127.0.0.2")
		} else {
			r.cli("network", "join", "--dir", dir, invite, "--my-host", "localhost", "--try-connect", "127.0.0.1")
		}
		if got := r.reject("network", "join", "--dir", dir+"2", invite, "--my-host", "localhost"); !strings.Contains(got, "already claimed") {
			t.Fatal(got)
		}
		dirs[id] = dir + "/nodes/" + id
		var node config.Node
		if err := local.Read(dirs[id]+"/config.json", &node); err != nil || node.Host != "localhost" || string(node.Kind()) != role || node.Endpoints["desk"] != fmt.Sprintf("https://localhost:%d", ps[0]) {
			t.Fatal("bad persisted identity, role, or host", err)
		}
		if k == 0 {
			if _, err := os.Stat(dirs[id] + "/control"); !os.IsNotExist(err) {
				t.Fatal("entry received control keys")
			}
		}
		cert, err := identity.In(dirs[id] + "/api").TLS()
		if err != nil || cert.Certificates[0].Leaf.VerifyHostname("localhost") != nil || cert.Certificates[0].Leaf.VerifyHostname("127.0.0.1") == nil {
			t.Fatal("wrong SAN", err)
		}
		r.startDir(id, dirs[id])
		r.wait("desk", func(s api.Status) bool { return s.Members[id].Phase == cluster.Active && s.Fleet[id].Session != "" })
		r.cli("--dir", dir+"/client", "status")
	}
	before := r.wait("desk", func(s api.Status) bool { return len(s.Fleet) == 4 })
	for id := range dirs {
		r.stop(id)
	}
	for id, dir := range dirs {
		r.startDir(id, dir)
	}
	s := r.wait("desk", func(s api.Status) bool {
		for id, prev := range before.Fleet {
			if cur := s.Fleet[id].Session; cur == "" || prev.Session == cur {
				return false
			}
		}
		return s.Leader != "" && len(s.Gateways) == 3
	})
	for id, p := range s.Members {
		if !strings.HasPrefix(p.API, "https://localhost:") || p.Kind().Votes() && !strings.HasPrefix(p.Compute.Peer, "https://localhost:") {
			t.Fatalf("lost hostname for %s: %v", id, p)
		}
	}
	r.cli("--dir", root+"/client", "--via", "book", "status")
	// A rejected host must be correctable with the same local proof.
	dir := r.dir + "/worker"
	r.cli("--dir", root+"/client", "network", "invite", "--id", "worker", "--role", "worker", "--port", fmt.Sprint(ps[0]), "--out", dir+".invite")
	if msg := r.reject("network", "join", "--dir", dir, dir+".invite", "--my-host", "LOCALHOST"); !strings.Contains(msg, "endpoint already reserved") {
		t.Fatal(msg)
	}
	r.cli("network", "join", "--dir", dir, dir+".invite", "--my-host", "127.0.0.2")
	var claim config.Claim
	if err := local.Read(dir+"/join.json", &claim); err != nil || claim.Host != "127.0.0.2" {
		t.Fatal("corrected host missing", err)
	}
	r.cli("network", "revoke", "--dir", root, "book")
	r.reject("--dir", r.dir+"/book/client", "status")
}

// T77: give each run of the same persisted cluster a private /etc/hosts.
// The host system and its resolver are untouched. Linux uses 127.0.0.1 as
// the source of loopback connections, so list it as a second address for
// incoming peer SAN verification. Check the first IP really was bound.
func TestVoterIPChangeT77(t *testing.T) {
	r := newRig(t, 1)
	r.stop("n0")
	nodes := []config.Machine{}
	for k, p := range ports(t, 3) {
		nodes = append(nodes, config.Machine{ID: fmt.Sprintf("v%d", k), Role: cluster.Voter, Host: fmt.Sprintf("v%d.test", k), Port: p})
	}
	root := r.dir + "/dns"
	if err := config.Bootstrap(root, nodes); err != nil {
		t.Fatal(err)
	}
	for _, first := range []int{2, 12} {
		hosts := ""
		for k, n := range nodes {
			hosts += fmt.Sprintf("127.0.0.%d %s\n", first+k, n.Host)
		}
		r.file("hosts", hosts+"127.0.0.1 localhost v0.test v1.test v2.test\n")
		run := func(bin string, args ...string) *exec.Cmd {
			base := []string{"--unshare-pid", "--as-pid-1", "--die-with-parent", "--cap-drop", "ALL",
				"--ro-bind", "/usr", "/usr", "--ro-bind", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64",
				"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--bind", r.dir, "/lab",
				"--ro-bind", r.dir + "/hosts", "/etc/hosts", "--chdir", "/lab", "/lab/" + bin}
			c := exec.Command("bwrap", append(base, args...)...)
			c.Env = []string{"GODEBUG=netdns=go", "GORACE=halt_on_error=1 atexit_sleep_ms=0", "GDAC_HOME=/lab/dns/client"}
			return c
		}
		for _, n := range nodes {
			cmd := run("gdacd", "--dir", "/lab/dns/nodes/"+n.ID)
			// Give each voter its own process group so the rig can stop
			// both bwrap and the daemon that holds the directory lock.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			f, err := os.Create(r.dir + "/" + n.ID + ".log")
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdout, cmd.Stderr = f, f
			err = cmd.Start()
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			r.procs[n.ID] = cmd
		}
		deadline := time.Now().Add(25 * time.Second)
		for k, n := range nodes {
			addr := fmt.Sprintf("127.0.0.%d:%d", first+k, n.Port)
			for {
				c, err := net.DialTimeout("tcp", addr, time.Second)
				if err == nil {
					c.Close()
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("missing listener %s: %v", addr, err)
				}
				time.Sleep(150 * time.Millisecond)
			}
		}
		for {
			b, err := run("gdac", "--json", "status").CombinedOutput()
			var s api.Status
			if err == nil && json.Unmarshal(b, &s) == nil && s.Leader != "" && len(s.Fleet) == 3 {
				if first == 2 {
					if out, err := run("gdac", "network", "access", "v1", "viewer").CombinedOutput(); err != nil {
						t.Fatalf("%v: %s", err, out)
					}
				} else if s.Members["v1"].Access != cluster.Viewer {
					t.Fatal("lost the committed access change after renumbering")
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("cluster not ready: %v %.1000s", err, b)
			}
			time.Sleep(250 * time.Millisecond)
		}
		for _, n := range nodes {
			r.stop(n.ID)
		}
		for _, n := range nodes {
			waitVoterUnlock(t, root+"/nodes/"+n.ID)
		}
	}
}

// Wait reaps bwrap. Check that gdacd released its lock before reusing the data.
func waitVoterUnlock(t *testing.T, dir string) {
	t.Helper()
	f, err := os.OpenFile(dir+"/daemon.lock", os.O_RDWR|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return
		}
		if err != unix.EWOULDBLOCK || time.Now().After(deadline) {
			t.Fatalf("waiting for %s to be released after bwrap exited: %v", f.Name(), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
