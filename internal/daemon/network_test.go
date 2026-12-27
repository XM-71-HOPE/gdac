package daemon

import (
	"bytes"
	"errors"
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
	if _, err := redeem(&n, c, "other", nil); err == nil {
		t.Fatal("wrong certificate accepted")
	}
	if w, err := redeem(&n, c, token, nil); err != nil || w != nil {
		t.Fatal(w, err)
	}
	if w, err := redeem(&n, c, token, nil); err != nil || len(w.Sealed) > 0 {
		t.Fatal("released credentials before learner addition")
	}
	other := c
	other.Proof = strings.Repeat("b", 32)
	if _, err := redeem(&n, other, token, nil); err == nil {
		t.Fatal("second claim accepted")
	}
	p := n.Nodes["b"]
	p.Phase = cluster.Learner
	n.Nodes["b"] = p
	if w, err := redeem(&n, c, token, nil); err != nil || string(w.Sealed) != "sealed" {
		t.Fatal("lost reply could not be recovered", err)
	}
	old := n.Tickets["b"]
	old.Expires = 1
	n.Tickets["b"] = old
	if _, err := redeem(&n, c, token, nil); err == nil {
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

func TestDeferredHostClaimT76(t *testing.T) {
	root := t.TempDir() + "/root"
	voter := config.Machine{ID: "desk", Role: cluster.Voter, Host: "desk.example", Port: 9870}
	if err := config.Bootstrap(root, []config.Machine{voter}); err != nil {
		t.Fatal(err)
	}
	p := voter.Participant()
	p.Phase = cluster.Active
	n := cluster.Network{Nodes: map[string]cluster.Participant{"desk": p}}
	m := config.Machine{ID: "rental", Role: cluster.Worker, Port: 9870, Access: cluster.Viewer}
	req := config.InviteRequest{Machine: m, Lifetime: time.Hour, RetryKey: make([]byte, 32)}
	i, a, err := config.IssueInvitation(root, "network", "desk", req, config.Client{Default: "desk", Endpoints: n.Gateways()}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := invite(&n, a); err != nil {
		t.Fatal(err)
	}
	again, _, err := config.IssueInvitation(root, "network", "desk", req, i.Seeds, true)
	if err != nil || !again.NeedsHost || !bytes.Equal(i.Key, again.Key) {
		t.Fatal("lost hostless invitation receipt", err)
	}
	claim := config.Claim{ID: m.ID, Proof: config.ID()}
	issuer := func() string { return root }
	retry := func() (*config.Welcome, error) { return redeem(&n, claim, a.Ticket.Fingerprint, issuer) }
	for _, h := range []string{"", "https://desk", "*.example", "Desk.Example"} {
		claim.Host = h
		if _, err := retry(); err == nil || n.Tickets[m.ID].Claim != "" || n.Nodes[m.ID].API != "" {
			t.Fatalf("consumed invitation with %q", h)
		}
	}
	claim.Host = "rental.example"
	if w, err := retry(); err != nil || w != nil || n.Nodes[m.ID].Phase != cluster.Invited {
		t.Fatal("failed to reserve", w, err)
	}
	claim.Host = "renamed.example"
	if _, err := retry(); err == nil {
		t.Fatal("replaced a reserved host")
	}
	claim.Host = "rental.example"
	issuer = func() string { return "" }
	if _, err := retry(); !errors.Is(err, errNoIssuer) {
		t.Fatal(err)
	}
	issuer = func() string { return root }
	// The authority writes its archive, then loses the state CAS. A retry
	// must sign the same public key and return the same certificate.
	m.Host = claim.Host
	before, err := config.BindEndpoints(root, m)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := retry(); err != nil || w != nil {
		t.Fatal("activation failed", err)
	}
	issuer = func() string { return "" }
	w, err := retry()
	if err != nil || w == nil || !bytes.Equal(before.API, w.EndpointCerts.API) || len(w.EndpointCerts.Control) != 0 || n.Nodes[m.ID].Phase != cluster.Active {
		t.Fatal("incorrect reply", err)
	}
	bad := *w
	bad.EndpointCerts.API = []byte("invalid")
	if i.InstallClaim(t.TempDir(), bad, claim.Host) == nil || i.InstallClaim(t.TempDir(), *w, "renamed.example") == nil {
		t.Fatal("accepted a substituted endpoint")
	}
	if err := i.InstallClaim(t.TempDir(), *w, claim.Host); err != nil {
		t.Fatal(err)
	}
	claim.Proof = config.ID()
	if _, err := retry(); err == nil {
		t.Fatal("second installation received credentials")
	}
}
