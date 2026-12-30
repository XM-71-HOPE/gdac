package packages

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func usageFile(t *testing.T, root, name, text string) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStorageUsageT88a(t *testing.T) {
	root := t.TempDir()
	usageFile(t, root, "packages/objects/blob/file", "123")
	usageFile(t, root, "packages/staging/partial/file", "45")
	usageFile(t, root, "packages/manifests/metadata", "ignored")
	usageFile(t, root, "packages/damaged-x/file", "67")
	usageFile(t, root, "work/outputs/result/file", "89")
	shared := usageFile(t, root, "work/bases/shared/file", "ab")
	usageFile(t, root, "work/instances/a/info", "c")
	usageFile(t, root, "work/uv-cache/data", "de")
	usageFile(t, root, "work/sessions/attempt/log", "f")
	usageFile(t, root, "inbox/external", "external")
	if err := os.Link(shared, root+"/work/instances/a/shared"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"/inbox", root+"/work/sessions/input"); err != nil {
		t.Fatal(err)
	}
	u, err := Measure(t.Context(), root)
	want := map[string]int64{"packages": 3, "staging": 2, "outputs": 2, "environments": 3, "cache": 2, "other": 3}
	if err != nil || u.Used != 15 || !maps.Equal(u.Breakdown, want) {
		t.Fatal(u, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Measure(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Rename(root+"/work", root+"/moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"/inbox", root+"/work"); err != nil {
		t.Fatal(err)
	}
	if _, err := Measure(t.Context(), root); err == nil {
		t.Fatal("trusted a redirected root")
	}
}

func TestStorageLimitPartialT88a(t *testing.T) {
	dir, src := t.TempDir(), t.TempDir()
	usageFile(t, src, "a", "1234")
	usageFile(t, src, "sub/b", "567890")
	m, err := Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := m.Identify()
	if err != nil {
		t.Fatal(err)
	}
	var needs []int64
	store := Store{Root: dir + "/packages", Admit: func(ctx context.Context, n int64) error {
		needs = append(needs, n)
		u, err := Measure(ctx, dir)
		if err != nil || u.Used+n != 10 {
			t.Fatalf("bad accounting: used %d, need %d, %v", u.Used, n, err)
		}
		return nil
	}}
	if err := store.Receive(m, d, func(_ int, e Entry) (io.ReadCloser, error) {
		if e.Path == "sub/b" {
			return io.NopCloser(strings.NewReader("56")), nil
		}
		return OpenFile(src, e)
	}); err == nil {
		t.Fatal("accepted partial data")
	}
	if err := store.Import(src, m, d); err != nil {
		t.Fatal(err)
	}
	if err := store.Import(src, m, d); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(needs, []int64{10, 4}) {
		t.Fatal(needs)
	}
	u, err := Measure(t.Context(), dir)
	if err != nil || u.Used != 10 || u.Breakdown["staging"] != 0 {
		t.Fatal(u, err)
	}
}

func TestStorageLimitConcurrentReceivesT88(t *testing.T) {
	dir := t.TempDir()
	limitErr := errors.New("over budget")
	store := Store{Root: dir + "/packages", Admit: func(ctx context.Context, n int64) error {
		u, err := Measure(ctx, dir)
		if err != nil {
			return err
		}
		if n+u.Used > 10 {
			return limitErr
		}
		return nil
	}}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, body := range []string{"abc123", "def456"} {
		src := t.TempDir()
		usageFile(t, src, "data", body)
		m, err := Scan(src)
		if err != nil {
			t.Fatal(err)
		}
		d, _, err := m.Identify()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			done <- store.ImportContext(t.Context(), src, m, d)
		}()
	}
	close(start)
	a, b := <-done, <-done
	if !(a == nil && b == limitErr || a == limitErr && b == nil) {
		t.Fatal(a, b)
	}
	if u, err := Measure(t.Context(), dir); err != nil || u.Used != 6 {
		t.Fatal(u, err)
	}
}
