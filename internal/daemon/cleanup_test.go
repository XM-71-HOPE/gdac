package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gdac/internal/control"
	"gdac/internal/local"
	"gdac/internal/runtime"
)

func TestInstanceReleaseT62(t *testing.T) {
	old := &control.Attempt{Node: "n", Instance: "old", Main: control.Command{Phase: control.Sealed}, Released: true}
	j := &control.Job{Instance: "new", Attempts: []*control.Attempt{old, {Node: "n", Instance: "new"}}}
	if instanceReason(j, "n", "old") == "" {
		t.Fatal("not permanently superseded yet")
	}
	j.Started = true
	if instanceReason(j, "n", "old") != "" || instanceReason(j, "n", "new") == "" {
		t.Fatal("wrong instance selected")
	}
	old.Uncertain = "pending"
	if instanceReason(j, "n", "old") == "" {
		t.Fatal("forgot unresolved use")
	}
}

func TestRetentionClockT82(t *testing.T) {
	const week = 7 * 24 * time.Hour
	now := time.Now()
	path := t.TempDir()
	used := gcProof{Used: true}
	if eligibility(path, used, false, week, now) != "" {
		t.Fatal("preview cannot delete manually")
	}
	if _, err := os.Stat(filepath.Join(path, "eligible_at")); !os.IsNotExist(err) {
		t.Fatal("preview changed the clock")
	}
	if eligibility(path, gcProof{Reason: "unresolved"}, true, week, now) == "" {
		t.Fatal("unresolved collected")
	}
	if eligibility(path, used, true, week, now.Add(week)) == "" || eligibility(path, used, true, week, now.Add(2*week-time.Second)) == "" {
		t.Fatal("retention began too early")
	}
	if eligibility(path, used, true, week, now.Add(2*week)) != "" {
		t.Fatal("retention restarted")
	}
	if err := local.Write(filepath.Join(path, "pinned"), true); err != nil {
		t.Fatal(err)
	}
	for _, automatic := range []bool{true, false} {
		if eligibility(path, used, automatic, week, now.Add(3*week)) != "pinned" {
			t.Fatal("pinned environment lost")
		}
	}
	if eligibility(t.TempDir(), gcProof{}, true, week, now) != "" {
		t.Fatal("unused superseded instance was retained")
	}
}

func TestCleanupPagesAndPolicyT82(t *testing.T) {
	s := &server{}
	s.executor.Backend.Root = t.TempDir()
	const total = gcPage + 1
	for i := range total {
		id := fmt.Sprintf("i%095d", i)
		d := filepath.Join(s.executor.Backend.Root, "instances", id)
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		if err := local.Write(d+"/instance", runtime.Instance{ID: id, Job: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	evidence := func(ctx context.Context, m map[string]string) (gcSnapshot, error) {
		calls++
		if len(m) > gcBatch || len(m) == 0 {
			t.Fatal(len(m))
		}
		v := gcSnapshot{Proof: map[string]gcProof{}}
		v.Policy.AutoGC = new(calls == 1)
		for id := range m {
			v.Proof[id] = gcProof{}
		}
		return v, nil
	}
	var count int
	for cursor := ""; ; {
		rows, next, err := s.collectPage(t.Context(), false, false, time.Now, cursor, true, evidence)
		if err != nil {
			t.Fatal(err)
		}
		count += len(rows)
		if b, _ := json.Marshal(rows); len(b) > maxStorageRowsBytes {
			t.Fatal(len(b))
		}
		if next == "" {
			break
		}
		if next <= cursor {
			t.Fatal(next)
		}
		cursor = next
	}
	if count != total {
		t.Fatal(count)
	}
	calls = 0
	rows, _, err := s.collectPage(t.Context(), true, true, time.Now, "", false, evidence)
	if err != nil || len(rows) != gcBatch || calls != 2 || rows[0].Reason != "removed instance" {
		t.Fatal(err, len(rows), calls)
	}
}
