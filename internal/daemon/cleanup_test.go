package daemon

import (
	"testing"

	"gdac/internal/control"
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
