//go:build gdac_landlock_lab

package integration

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/runtime"
)

func TestUnixIPCLab(t *testing.T) {
	if os.Getenv("GDAC_UNIX_LAB") != "1" || os.Getenv("GDAC_UNIX_PYTHON_LAB") != "1" {
		t.Skip("requires the disposable Python Worker lab")
	}
	r, node := unixRig(t, false)
	var report runtime.NativeReport
	if err := json.Unmarshal([]byte(r.cli("--json", "runtime", "setup", "native", "--dir", node)), &report); err != nil {
		t.Fatal(err)
	}
	mode := report.IPC
	pub := r.dir + "/public.sock"
	external, e := net.Listen("unix", pub)
	if e != nil {
		t.Fatal(e)
	}
	defer external.Close()
	// ABI 8 relies on DAC. Later kernels also restrict pathname socket
	// resolution, even on a socket with world-writable permissions.
	perms := os.FileMode(0600)
	if report.LandlockABI >= 9 {
		perms = 0666
	}
	if e := os.Chmod(pub, perms); e != nil {
		t.Fatal(e)
	}
	secret := r.dir + "/private-key"
	if e := os.WriteFile(secret, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(secret, 0644); e != nil {
		t.Fatal(e)
	}
	job := func(name, spec string) string {
		return strings.Fields(r.cli("submit", r.file(name+".toml", `name="`+name+`"
[requires]
ram="64 MiB"
[commands]
`+spec)))[0]
	}
	out := func(id, key string) string {
		b, _ := os.ReadFile(filepath.Join(node, "work", "outputs", id, key))
		return string(b)
	}
	finish := func(id string) {
		s := r.wait("v", func(s api.Status) bool {
			j := s.Jobs[id]
			return j != nil && j.Latest() != nil && j.Result != "" && j.Allocation == nil && j.Latest().Released
		})
		if s.Jobs[id].Result != control.Succeeded {
			t.Log(r.cli("logs", id))
			t.Fatal("failed", id)
		}
	}
	a := job("first", fmt.Sprintf(`start='''
cd "$GDAC_TMP"
exec /usr/bin/python3 -ISB - %s <<'EOF'
import os,sys,socket,time
from pathlib import Path
out=Path(os.environ["GDAC_OUTPUTS"])
mode=sys.argv[1]
if mode=="private-shm":
 Path("/dev/shm/shared").write_text("one")
else:
 try: os.listdir("/dev/shm")
 except PermissionError: pass
 else: raise AssertionError("host shared memory")
s=socket.socket(socket.AF_UNIX)
s.bind("first.sock")
os.chmod("first.sock",0o666)
s.listen(4)
s.settimeout(.2)
out.joinpath("ready").write_text(str(os.getuid())+" "+os.environ["TMPDIR"])
until=time.monotonic()+65
while not Path("done").exists():
 assert time.monotonic()<until
 try: c,_=s.accept()
 except TimeoutError: continue
 assert c.recv(5)==b"pause"
 c.sendall(b"ack")
 c.close()
EOF
'''
interrupt='''
cd "$GDAC_TMP"
exec /usr/bin/python3 -ISB - %s <<'EOF'
import os,socket,sys
from pathlib import Path
mode=sys.argv[1]
if mode=="private-shm":
 assert Path("/dev/shm/shared").read_text()=="one"
s=socket.socket(socket.AF_UNIX)
s.settimeout(4)
s.connect(os.environ["TMPDIR"]+"/first.sock")
s.sendall(b"pause")
assert s.recv(3)==b"ack"
Path(os.environ["GDAC_OUTPUTS"],"interrupt").write_text("ack")
Path("done").touch()
EOF
'''
resume='''
set -eu
test ! -e tmp/done
test ! -e /dev/shm/shared
test ! -e "$TMPDIR/first.sock"
echo "$TMPDIR" >outputs/again
'''
finalize="test -s outputs/again"
`, mode, mode))
	r.wait("v", func(s api.Status) bool {
		j := s.Jobs[a]
		return j != nil && j.Status() == "running" && len(strings.Fields(out(a, "ready"))) == 2
	})
	prev := strings.Fields(out(a, "ready"))
	first := prev[1]
	t.Log("first UID", prev[0])
	b := job("second", fmt.Sprintf(`start='''
cd "$GDAC_TMP"
exec /usr/bin/python3 -ISB - %s %s %s %s %s %s %s <<'EOF'
from pathlib import Path
import os,sys,socket,errno
assert os.getuid()!=int(sys.argv[1])
if sys.argv[3]=="private-shm":
 assert not Path("/dev/shm/shared").exists()
 Path("/dev/shm/shared").write_text("two")
assert "SSH_AUTH_SOCK" not in os.environ
for path in sys.argv[5:]:
 try:Path(path).read_bytes()
 except PermissionError:pass
 else:raise AssertionError("unauthorized read")
for path in [sys.argv[2]+"/first.sock",sys.argv[4]]:
 with socket.socket(socket.AF_UNIX) as s:
  try:s.connect(path)
  except PermissionError as e:assert e.errno==errno.EACCES
  else:raise AssertionError("cross-Job or external connection")
with socket.socket(socket.AF_UNIX) as s:
 s.bind("first.sock")
Path(os.environ["GDAC_OUTPUTS"],"second").write_text(str(os.getuid()))
EOF
'''
`, prev[0], first, mode, pub, secret, node+"/config.json", node+"/work/outputs/"+a+"/ready"))
	finish(b)
	t.Log("second UID", out(b, "second"), "cross-Job and external connections denied")
	r.cli("pause", a)
	r.wait("v", func(s api.Status) bool {
		j := s.Jobs[a]
		return j != nil && j.Status() == "paused" && j.Allocation == nil
	})
	if out(a, "interrupt") != "ack" {
		t.Fatal("failed to use same-Attempt socket")
	}
	t.Log("interrupt acknowledged")
	r.cli("resume", a)
	finish(a)
	again := strings.TrimSpace(out(a, "again"))
	if again == "" || first == again {
		t.Fatal("invalid new alias")
	}
	t.Log("resumed fresh")
}
