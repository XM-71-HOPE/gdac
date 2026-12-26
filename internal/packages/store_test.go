package packages

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestStageRetryAndReuseT07(t *testing.T) {
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"data/1", "data/2"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m, err := Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := m.Identify()
	if err != nil {
		t.Fatal(err)
	}
	store := Store{Root: t.TempDir()}
	calls := map[string]int{}
	fetch := func(i int, e Entry) (io.ReadCloser, error) {
		calls[e.Path]++
		if i == 2 && calls[e.Path] == 1 {
			return nil, errors.New("interrupted")
		}
		return OpenFile(src, e)
	}
	if store.Receive(m, id, fetch) == nil {
		t.Fatal("incomplete transfer succeeded")
	}
	if _, err := os.Stat(store.Path(id)); !os.IsNotExist(err) {
		t.Fatal("partial tree exposed")
	}
	for range 2 {
		if err := store.Receive(m, id, fetch); err != nil {
			t.Fatal(err)
		}
	}
	if calls["data/1"] != 1 || calls["data/2"] != 2 {
		t.Fatal(calls)
	}
	if err := os.WriteFile(filepath.Join(src, "data/1"), []byte("damage"), 0600); err != nil {
		t.Fatal(err)
	}
	if Verify(src, id) == nil || Verify(store.Path(id), id) != nil {
		t.Fatal("replica not independent")
	}
}
func TestRejectUnsafeSources(t *testing.T) {
	src := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(src, "outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(src); err == nil {
		t.Fatal("followed link")
	}
	for _, path := range []string{"../outside", "/root", "a//b", "."} {
		m := Manifest{{Path: path, Dir: true}}
		if _, _, err := m.Identify(); err == nil {
			t.Fatal(path)
		}
	}
}
