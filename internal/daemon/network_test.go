package daemon

import (
	"strings"
	"testing"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
)

func TestEnrollmentProofAndRetirement(t *testing.T) {
	n := cluster.Network{Nodes: map[string]cluster.Participant{"a": {Phase: cluster.Active, Compute: &cluster.Member{ID: "a"}}}}
	st, _ := control.Decode(nil)
	if retire(st, &n, "a") == nil {
		t.Fatal("removed last voter")
	}
	m := config.Machine{ID: "b", Host: "127.0.0.1", Port: 9870}
	token := strings.Repeat("f", 64)
	a := config.Admission{Machine: m, Ticket: cluster.Enrollment{Fingerprint: token, Expires: time.Now().Add(time.Minute).Unix(), Sealed: []byte("sealed")}}
	if err := invite(&n, a); err != nil {
		t.Fatal(err)
	}
	colliding := a
	colliding.Machine.ID = "c"
	colliding.Machine.Port++
	if invite(&n, colliding) == nil {
		t.Fatal("overlapping endpoints accepted")
	}
	c := config.Claim{ID: m.ID, Proof: strings.Repeat("a", 32)}
	if _, err := redeem(&n, c, "other"); err == nil {
		t.Fatal("wrong certificate accepted")
	}
	if w, err := redeem(&n, c, token); err != nil || w != nil {
		t.Fatal(w, err)
	}
	if w, err := redeem(&n, c, token); err != nil || len(w.Sealed) > 0 {
		t.Fatal("released credentials before learner addition")
	}
	other := c
	other.Proof = strings.Repeat("b", 32)
	if _, err := redeem(&n, other, token); err == nil {
		t.Fatal("second claim accepted")
	}
	p := n.Nodes["b"]
	p.Phase = cluster.Learner
	n.Nodes["b"] = p
	if w, err := redeem(&n, c, token); err != nil || string(w.Sealed) != "sealed" {
		t.Fatal("lost reply could not be recovered", err)
	}
	old := n.Tickets["b"]
	old.Expires = 1
	n.Tickets["b"] = old
	if _, err := redeem(&n, c, token); err == nil {
		t.Fatal("expired invitation")
	}
	if err := retire(st, &n, "b"); err != nil {
		t.Fatal(err)
	}
	if n.Nodes["b"].Phase != cluster.Removing || len(n.Tickets) != 0 {
		t.Fatal(n)
	}
}

func TestRetirementHoldsPausedJobAndTransfers(t *testing.T) {
	n := cluster.Network{Nodes: map[string]cluster.Participant{"a": {Phase: cluster.Active}, "b": {Phase: cluster.Active}}}
	st, _ := control.Decode(nil)
	st.Jobs["train"] = &control.Job{Started: true, Intent: control.Pause, Attempts: []*control.Attempt{{Node: "b", Released: true, Interrupted: "pause"}}}
	if retire(st, &n, "b") == nil {
		t.Fatal("paused job abandoned")
	}
	st.Jobs["train"].Result = control.Failed
	st.Catalog.Transfers = map[string]*control.Transfer{"t": {Source: "b", Target: "a"}}
	if retire(st, &n, "b") == nil {
		t.Fatal("transfer abandoned")
	}
	st.Catalog.Transfers["t"].Done = true
	if err := retire(st, &n, "b"); err != nil {
		t.Fatal(err)
	}
}
