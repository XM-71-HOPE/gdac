package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"gdac/internal/local"
	"gdac/internal/packages"
	"golang.org/x/sys/unix"
)

func TestUnixAdmission(t *testing.T) {
	b := Backend{}
	if _, err := b.pool(); err == nil {
		t.Fatal("implicit Unix authorization")
	}
	p, err := b.identities()
	if err != nil || p != (uidPool{45000, 49095, 44999}) {
		t.Fatal(p, err)
	}
	b.UnixFirst = 10000
	if _, err := b.identities(); err == nil {
		t.Fatal("accepted incomplete pool")
	}
	b.UnixLast = 10010
	b.UnixReadGID = 10011
	if p, err = b.identities(); err != nil || p != (uidPool{10000, 10010, 10011}) {
		t.Fatal(p, err)
	}
	if _, err := restrictedCommand(Session{Unix: &jobIdentity{0, 45120}}, "execute"); err == nil {
		t.Fatal("accepted privileged command")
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
	payload, err := json.Marshal(i)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.Write(filepath.Join(dir, "unix-binding"), sha256.Sum256(payload)); err != nil {
		t.Fatal(err)
	}
	if err := i.checkSeal(dir); err == nil {
		t.Fatal("reused an older sandboxed instance as unsandboxed")
	}
	if err := i.save(dir); err != nil {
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
	if _, err := b.pool(); err == nil {
		t.Fatal("Unix identity without a local opt-in")
	}
}

func TestUnixOptOutPermitsOnlyRelease(t *testing.T) {
	b := Backend{Node: "node", Root: t.TempDir()}
	who, err := b.lease("job", uidPool{45000, 45000, 44999})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(b.Root, "sessions", "a")
	s := Session{Node: b.Node, Job: "job", Attempt: "a", Work: work,
		Outputs: filepath.Join(b.Root, "outputs", "job"), Tmp: filepath.Join(work, "tmp"), Unix: who}
	control := filepath.Join(work, ".control")
	if err := os.MkdirAll(control, 0700); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.Write(filepath.Join(control, "binding"), unixBinding(payload)); err != nil {
		t.Fatal(err)
	}
	if err := b.CanExecute(s); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatal("missing local authorization check", err)
	}
	if err := b.ExecCommand(Command{ID: "hook", Session: s, Script: "true"}); err == nil {
		t.Fatal("accepted a new command after opt-out")
	}
	if _, err := os.Stat(filepath.Join(b.Root, "commands", "hook")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reserved command after opt-out")
	}
	for range 2 {
		if err := b.CloseSession(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.CanExecute(s); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatal("closed session remained available", err)
	}
	s.Unix.UID++
	if err := b.CloseSession(s); err == nil {
		t.Fatal("accepted a changed identity during release")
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
	if err := fake.check(); err == nil || !strings.Contains(err.Error(), "unexpected device") {
		t.Fatalf("regular file instead of character device: %v", err)
	}
	if err := os.Symlink(file, file+"-alias"); err != nil {
		t.Fatal(err)
	}
	fake.path += "-alias"
	if err := fake.check(); !errors.Is(err, unix.ELOOP) {
		t.Fatalf("device redirect: %v", err)
	}
}

func TestPrivateReceiptT92b(t *testing.T) {
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"data/input", "script"} {
		mode := os.FileMode(0600)
		if name == "script" {
			mode = 0700
		}
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	m, err := packages.Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := m.Identify()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	b := Backend{Root: filepath.Join(root, "work"), AllowUnsandboxed: true, UnixFirst: 45101, UnixLast: 45102, UnixReadGID: 45101}
	store := packages.Store{Root: filepath.Join(root, "packages"), PrepareObject: b.PrepareObject}
	if err := store.Import(src, m, id); err != nil {
		t.Fatal(err)
	}
	// Emulate an interrupted finalization after some entries were shared.
	// Exercise the private path as the current test user, without chown.
	stage := filepath.Join(store.Root, "staging", id)
	if err := os.Rename(store.Path(id), stage); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "data", "data/input", "script"} {
		mode := os.FileMode(0750)
		if name == "data/input" {
			mode = 0640
		}
		if err := os.Chmod(filepath.Join(stage, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	store.PrepareObject = func(path string) error { return readGroupTree(path, 0, false) }
	if err := store.Receive(m, id, func(_ int, _ packages.Entry) (io.ReadCloser, error) {
		t.Fatal("refetched verified staging content")
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "data", "data/input", "script"} {
		info, err := os.Stat(filepath.Join(store.Path(id), name))
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("not private", name, info, err)
		}
	}
	if err := packages.Verify(store.Path(id), id); err != nil {
		t.Fatal(err)
	}
	// Neither a symlink nor a hard link can change an external file's mode.
	external := filepath.Join(src, "script")
	if err := os.Chmod(external, 0750); err != nil {
		t.Fatal(err)
	}
	for _, link := range []func(string, string) error{os.Symlink, os.Link} {
		dir := t.TempDir()
		if err := link(external, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if readGroupTree(dir, 0, false) == nil {
			t.Fatal("accepted external link")
		}
		if st, err := os.Stat(external); err != nil || st.Mode().Perm() != 0750 {
			t.Fatal("changed source", err)
		}
	}
}
