package runcheck

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLocalRefresh(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), strings.Repeat("n", 110))
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	m := &Monitor{node: "desk", probe: func(_ context.Context, name string) (string, error) {
		if calls.Add(1) <= 3 {
			return "", errors.New("unavailable")
		}
		return "bubblewrap", nil
	}}
	initial := m.Refresh(ctx, "--all")
	stop, err := m.Listen(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	st, err := os.Stat(filepath.Join(dir, "runtime.sock"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	if _, err := Request(ctx, dir, "arbitrary"); err == nil {
		t.Fatal("accepted unknown probe")
	}
	prev := m.Snapshot()
	r, err := Request(ctx, dir, "native")
	if err != nil || len(r.Runtimes) != 1 || r.Node != "desk" || r.Runtimes["native"].Status != "available" || calls.Load() != 4 {
		t.Fatal(r, err, calls.Load())
	}
	if initial.Runtimes["native"].Status != "unavailable" || prev["native"].Status != "unavailable" || m.Snapshot()["venv"].Status != "unavailable" || m.Snapshot()["native"].Status != "available" {
		t.Fatal("snapshot was not replaced correctly")
	}
}
