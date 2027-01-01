package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gdac/internal/local"
)

func trackTestScratch(t *testing.T, b Backend, s Session, instance string) ScratchOwner {
	t.Helper()
	if err := local.Write(filepath.Join(s.Work, "session"), s); err != nil {
		t.Fatal(err)
	}
	if err := b.TrackScratch(s, instance); err != nil {
		t.Fatal(err)
	}
	return ScratchOwner{b.Node, s.Job, s.Attempt, instance}
}

func checkScratchCleanup(t *testing.T, b Backend, s Session, o ScratchOwner) {
	t.Helper()
	for range 2 {
		if err := b.CleanScratch(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{s.Tmp, filepath.Join(s.Work, retiredScratch), filepath.Join(b.Root, pendingScratch, s.Attempt)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("not reclaimed %s: %v", path, err)
		}
	}
	if _, err := os.Stat(s.Work + "/session"); err != nil {
		t.Fatal(err)
	}
}

func writeScratchValue(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(dir+"/value", []byte("protected"), 0600); err != nil {
		t.Fatal(err)
	}
}
func checkScratchValue(t *testing.T, dir string) {
	t.Helper()
	if v, err := os.ReadFile(dir + "/value"); err != nil || string(v) != "protected" {
		t.Fatalf("changed %s: %q, %v", dir, v, err)
	}
}
func nativeScratch(t *testing.T) (Backend, Session) {
	t.Helper()
	b := Backend{Root: t.TempDir(), Node: "n"}
	i := Instance{ID: "i", Job: "job"}
	i.Env.Runtime = "native"
	dir := filepath.Join(b.Root, "instances", i.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := i.save(dir); err != nil {
		t.Fatal(err)
	}
	s, err := b.OpenSession("job", "job-a1", "i", "native", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeScratchValue(t, s.Tmp)
	writeScratchValue(t, s.Outputs)
	return b, s
}

func TestScratchCrashT89b(t *testing.T) {
	b, s := nativeScratch(t)
	o := trackTestScratch(t, b, s, "i")
	next, err := b.OpenSession("job", "job-a2", "i", "native", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeScratchValue(t, next.Tmp)
	external := t.TempDir()
	writeScratchValue(t, external)
	home := s.Tmp + "/.cache"
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	for n := range 260 {
		if err := os.WriteFile(fmt.Sprintf("%s/item%d", home, n), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"out": s.Outputs, "external": external, "next": next.Tmp, "loop": "."} {
		if err := os.Symlink(target, home+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(external+"/value", home+"/link"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.CleanScratch(ctx, o); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkScratchValue(t, s.Tmp)
	// Simulate a crash after detachment and one unlink. The exposed
	// path has since been reused, so even it must be left intact.
	retired := filepath.Join(s.Work, retiredScratch)
	if err := os.Rename(s.Tmp, retired); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(retired + "/value"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.Tmp, 0700); err != nil {
		t.Fatal(err)
	}
	writeScratchValue(t, s.Tmp)
	b = Backend{Root: b.Root, Node: b.Node}
	for range 2 {
		if err := b.CleanScratch(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(retired); !os.IsNotExist(err) {
		t.Fatal("remaining scratch", err)
	}
	if ids, err := b.PendingScratch(); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	for _, dir := range []string{s.Tmp, external, s.Outputs, next.Tmp} {
		checkScratchValue(t, dir)
	}
}

func TestScratchRejectReplacementT89c(t *testing.T) {
	for _, kind := range []string{"session-path", "session-id", "damaged", "owner", "tmp-link", "directory", "work-link", "work-copy", "session-link", "pending-link", "pending-corrupt"} {
		t.Run(kind, func(t *testing.T) {
			b, s := nativeScratch(t)
			o := trackTestScratch(t, b, s, "i")
			original := s.Tmp
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			redirect := func(name string) {
				must(os.Rename(name, name+".old"))
				must(os.Symlink(name+".old", name))
			}
			record := s.Work + "/session"
			index := filepath.Join(b.Root, pendingScratch, s.Attempt)
			switch kind {
			case "session-path":
				s.Tmp = s.Outputs
				must(local.Write(record, s))
			case "session-id":
				s.Attempt = "job-a2"
				must(local.Write(record, s))
			case "damaged":
				must(os.WriteFile(record, []byte("{"), 0600))
			case "owner":
				o.Instance = "someone-else"
			case "tmp-link", "directory":
				must(os.Rename(original, original+".old"))
				if kind == "tmp-link" {
					must(os.Symlink(s.Outputs, original))
				} else {
					must(os.Mkdir(original, 0700))
					writeScratchValue(t, original)
				}
				original += ".old"
			case "work-link":
				redirect(s.Work)
			case "work-copy":
				must(os.Rename(s.Work, s.Work+".old"))
				must(os.Mkdir(s.Work, 0700))
				must(local.Write(record, s))
				must(os.Rename(s.Work+".old/tmp", s.Tmp))
			case "session-link":
				redirect(record)
			case "pending-link":
				redirect(index)
			case "pending-corrupt":
				must(os.WriteFile(index, []byte("{}"), 0600))
			}
			if err := b.CleanScratch(t.Context(), o); err == nil {
				t.Fatal("unexpected cleanup success")
			}
			checkScratchValue(t, original)
			checkScratchValue(t, s.Tmp)
			checkScratchValue(t, s.Outputs)
			if _, err := os.Lstat(index); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestScratchNeverAdoptT89c(t *testing.T) {
	b, s := nativeScratch(t)
	if _, err := b.OpenSession(s.Job, s.Attempt, "i", "native", nil, nil); err == nil {
		t.Fatal("adopted existing directory")
	}
	if err := local.Write(s.Work+"/session", s); err != nil {
		t.Fatal(err)
	}
	if err := b.CleanScratch(t.Context(), ScratchOwner{b.Node, s.Job, s.Attempt, "i"}); err != nil {
		t.Fatal(err)
	}
	checkScratchValue(t, s.Tmp)
	if err := b.TrackScratch(s, "other"); err == nil {
		t.Fatal("accepted mismatched instance")
	}
	if err := os.Rename(s.Tmp, s.Tmp+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.Tmp, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.TrackScratch(s, "i"); err == nil {
		t.Fatal("tracked replacement")
	}
	checkScratchValue(t, s.Tmp+".old")
}
