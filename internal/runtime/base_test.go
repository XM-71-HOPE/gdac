package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/local"
)

func TestRecoverBasesT81(t *testing.T) {
	b := Backend{Root: t.TempDir()}
	makeDir := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	base := func(c string, ready bool) string {
		key := strings.Repeat(c, 64)
		d := makeDir(filepath.Join(b.Root, "bases", key))
		if ready {
			if err := local.Write(d+"/ready", key); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	link := func(id, path string) string {
		d := makeDir(filepath.Join(b.Root, "instances", id))
		if err := os.Link(path+"/ready", d+"/base"); err != nil {
			t.Fatal(err)
		}
		return d
	}
	partial := base("a", false)
	orphan := base("b", true)
	staged := link(".base-ref-123", orphan)
	live := base("c", true)
	pinned := link("valid", live)
	damaged := base("d", false)
	old := makeDir(filepath.Join(b.Root, "instances", "old"))
	if err := local.Write(old+"/instance", Instance{Base: filepath.Base(damaged)}); err != nil {
		t.Fatal(err)
	}
	unused := base("e", true)
	lock, err := b.baseBuildLock(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.RecoverBases(); err == nil {
		t.Fatal("accepted recovery with a live build")
	}
	if _, err := os.Stat(partial); err != nil {
		t.Fatal(err)
	}
	lock.Close()
	for range 2 {
		if err := b.RecoverBases(); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{staged, partial, orphan, unused} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal(path, err)
			}
		}
		if err := checkReference(pinned, live); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(damaged); err != nil {
			t.Fatal(err)
		}
	}
}
