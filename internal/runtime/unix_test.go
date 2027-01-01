package runtime

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

func TestUnixLabAdmission(t *testing.T) {
	voters := map[string]string{"v": "https://127.0.0.1:12345"}
	var b Backend
	b.AllowLocalExperiment("::1", voters, true)
	if b.localLab != unixCandidate {
		t.Fatal("mismatched build gate")
	}
	for _, bad := range []string{"", "localhost", "0.0.0.0", "192.0.2.1"} {
		b.AllowLocalExperiment(bad, voters, true)
		if b.localLab {
			t.Fatalf("accepted host %q", bad)
		}
	}
	for _, bad := range []string{"https://example.invalid", "https://192.0.2.1:9870", "http://127.0.0.1:9870", ""} {
		b.AllowLocalExperiment("127.0.0.1", map[string]string{"v": voters["v"], "untrusted": bad}, true)
		if b.localLab {
			t.Fatalf("accepted remote voter %q", bad)
		}
	}
	b.AllowLocalExperiment("127.0.0.1", nil, true)
	if b.localLab {
		t.Fatal("accepted missing voters")
	}
	if _, err := b.pool(); err == nil {
		t.Fatal("accepted a controller without a pool")
	}
	if _, err := restrictedCommand(Session{Unix: &jobIdentity{45101, 45120}, GPUs: []string{"unapproved"}}, "execute"); err == nil {
		t.Fatal("accepted GPU without approval")
	}
	if err := checkCredentials(&jobIdentity{}); err == nil {
		t.Fatal("accepted root identity")
	}
	if err := b.PrepareInstance(t.Context(), Instance{ID: "i", Job: "j", Unix: &jobIdentity{45101, 45120}}); err == nil {
		t.Fatal("accepted caller credentials")
	}
}

func TestUnixPoolAndConcurrentLeases(t *testing.T) {
	for _, p := range []uidPool{{}, {9999, 10001, 15000}, {12000, 11000, 15000}, {12000, 12000, 12000}, {12000, 12001, 65534}, {20000, 24096, 30000}} {
		if p.validate() == nil {
			t.Fatalf("invalid pool: %+v", p)
		}
	}
	p := uidPool{45101, 45102, 45120}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	b := Backend{Root: t.TempDir()}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			w, err := b.lease("one", p)
			if err != nil || w.UID != p.First || w.Read != p.Read {
				t.Errorf("inconsistent lease %+v %v", w, err)
			}
		})
	}
	wg.Wait()
	second, err := b.lease("two", p)
	if err != nil || second.UID != p.Last {
		t.Fatalf("duplicate lease %+v %v", second, err)
	}
	restored := Backend{Root: b.Root}
	if _, err := restored.lease("three", p); err == nil {
		t.Fatal("reissued possibly live identity")
	}
	who, err := restored.lease("one", p)
	if err != nil || who.UID != p.First {
		t.Fatal("identity changed after restart")
	}
	if err := os.WriteFile(filepath.Join(b.Root, "identities", "45101"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.lease("three", p); err == nil || strings.Contains(err.Error(), "exhausted") {
		t.Fatal("ignored corrupt lease")
	}
}

func TestUnixBindingCannotDowngrade(t *testing.T) {
	b := Backend{Root: t.TempDir(), Node: "w"}
	dir := filepath.Join(b.Root, "instances", "env")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	i := Instance{ID: "env", Job: "job", Unix: &jobIdentity{45101, 45120}}
	if err := i.save(dir); err != nil {
		t.Fatal(err)
	}
	if err := i.checkSeal(dir); err != nil {
		t.Fatal(err)
	}
	i.Unix.UID++
	if err := i.checkSeal(dir); err == nil {
		t.Fatal("identity substitution accepted")
	}
	i.Unix = nil
	if err := local.Write(filepath.Join(dir, "instance"), i); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CheckInstance(i.ID, i.Job); err == nil {
		t.Fatal("missing Unix binding allowed a backend change")
	}
	if err := os.MkdirAll(filepath.Join(b.Root, "sessions", "attempt", ".control"), 0700); err != nil {
		t.Fatal(err)
	}
	// No command is executed: check that the independent marker is honored
	// even when the untrusted metadata points at an unrelated work directory.
	s := Session{Node: b.Node, Job: i.Job, Attempt: "attempt", Work: t.TempDir()}
	if err := b.checkBinding(s); err == nil {
		t.Fatal("lost session binding accepted")
	}
	s.Unix = &jobIdentity{45101, 45120}
	if err := b.validateSession(s); err == nil {
		t.Fatal("forged work path accepted")
	}
	if !unixCandidate {
		if _, err := restrictedCommand(s, "execute"); err == nil {
			t.Fatal("non-experimental helper was enabled")
		}
	}
}

func TestUnixManagedPathAndPolicy(t *testing.T) {
	dir := t.TempDir()
	b := Backend{Root: filepath.Join(dir, "work")}
	external := filepath.Join(dir, "external")
	if err := os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.exposeObjects(Instance{Managed: map[string]string{"data": strings.Repeat("a", 64)}, Inputs: map[string]string{"data": external}, Unix: &jobIdentity{45101, 45120}}); err == nil {
		t.Fatal("arbitrary external path accepted")
	}
	alias := filepath.Join(dir, "redirect")
	if err := os.Symlink(external, alias); err != nil {
		t.Fatal(err)
	}
	if err := grantDirectory(alias, 45120, 0710); err == nil {
		t.Fatal("followed symlink")
	}
	for _, name := range []string{"", ".", "/", dir + "/../outside", "relative"} {
		if err := allowPath(-1, name, llRO, false); err == nil || errors.Is(err, unix.EBADF) {
			t.Fatal("path not rejected", name)
		}
	}
	if llRW&(unix.LANDLOCK_ACCESS_FS_MAKE_CHAR|unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK|unix.LANDLOCK_ACCESS_FS_IOCTL_DEV) != 0 || llRO&(llWrite|unix.LANDLOCK_ACCESS_FS_TRUNCATE) != 0 {
		t.Fatal("unexpected file rights")
	}
	if filePolicy(8).FS&unix.LANDLOCK_ACCESS_FS_IOCTL_DEV == 0 || filePolicy(9).FS&unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX == 0 || filePolicy(10).Net&unix.LANDLOCK_ACCESS_NET_BIND_UDP == 0 {
		t.Fatal("missing capability restrictions")
	}
}

func TestUnixPrepareEvidenceAndDiagnostics(t *testing.T) {
	b := Backend{Root: t.TempDir()}
	base := filepath.Join(b.Root, "bases", strings.Repeat("b", 64))
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "unix-building")
	if err := local.Write(marker, "maybe-live"); err != nil {
		t.Fatal(err)
	}
	if err := b.RecoverBases(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("discarded unverified builder")
	}
	var out limitedDiagnostic
	n, err := io.Copy(&out, io.LimitReader(strings.NewReader(strings.Repeat("z", 32768)), 32768))
	if n != 32768 || err != nil || out.Len() != 1024 {
		t.Fatal(n, err, out.Len())
	}
}

func TestUnixPhysicalGate(t *testing.T) {
	b := Backend{}
	voters := map[string]string{"v": "https://127.0.0.1:4567"}
	t.Setenv("GDAC_UNIX_GPU_LAB", "")
	b.AllowLocalExperiment("127.0.0.1", voters, false)
	if b.localLab || b.localGPU {
		t.Fatal("implicit physical enablement")
	}
	t.Setenv("GDAC_UNIX_GPU_LAB", "1")
	b.AllowLocalExperiment("127.0.0.1", voters, false)
	if b.localGPU != gpuCandidate || b.localLab != gpuCandidate {
		t.Fatal("physical build gate")
	}
	b.AllowLocalExperiment("127.0.0.1", voters, true)
	if b.localGPU {
		t.Fatal("virtual controller gained physical access")
	}
	b.AllowLocalExperiment("192.0.2.1", voters, false)
	if b.localLab || b.localGPU {
		t.Fatal("non-loopback physical worker")
	}
}
func TestUnixNvidiaMapping(t *testing.T) {
	const id = "GPU-12345678-abcd-1111-2222-123456789abc"
	const other = "GPU-98765432-abcd-1111-2222-123456789abc"
	const proc = "proc/driver/nvidia/gpus/"
	device := func(uuid, minor string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("GPU UUID:\t " + uuid + "\nDevice Minor: \t" + minor + "\n")}
	}
	inventory := fstest.MapFS{
		proc + "0000:00:00.0/information": device(other, "1"),
		proc + "0000:11:00.0/information": device(id, "6"),
		"proc/devices":                    {Data: []byte("Character devices:\n195 nvidia\n511 nvidia-uvm\nBlock devices:\n")},
	}
	dev, err := nvidiaMapping(inventory, id)
	if err != nil || len(dev) != 3 || dev[0] != (characterDevice{"/dev/nvidia6", 195, 6}) || dev[1] != (characterDevice{"/dev/nvidiactl", 195, 255}) || dev[2] != (characterDevice{"/dev/nvidia-uvm", 511, 0}) {
		t.Fatalf("unexpected mapping: %v %v", dev, err)
	}
	for _, bad := range []string{"GPU-12345678", id + "/x", "MIG-" + id, "virtual", "cuda:0", "GPU-99999999-0000-1111-aaaa-123456789abc"} {
		if _, err := nvidiaMapping(inventory, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, bad := range []*fstest.MapFile{device(id, "0"), device(other, "6"), device(other, "255"), device(other, "../../path")} {
		inventory[proc+"0000:00:00.0/information"] = bad
		if _, err := nvidiaMapping(inventory, id); err == nil {
			t.Fatal("accepted ambiguous driver identity")
		}
	}
	delete(inventory, proc+"0000:00:00.0/information")
	delete(inventory, "proc/devices")
	if _, err := nvidiaMapping(inventory, id); err == nil {
		t.Fatal("missing UVM")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	fake := characterDevice{file, 195, 6}
	if err := fake.allow(-1); err == nil || !strings.Contains(err.Error(), "unexpected device") {
		t.Fatalf("regular file instead of character device: %v", err)
	}
	if err := os.Symlink(file, file+"-alias"); err != nil {
		t.Fatal(err)
	}
	fake.path += "-alias"
	if err := fake.allow(-1); !errors.Is(err, unix.ELOOP) {
		t.Fatalf("device redirect: %v", err)
	}
}
