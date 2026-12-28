package daemon

import (
	"encoding/json"
	"strings"
	"testing"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/packages"
)

func TestWorkerStorageAuthority(t *testing.T) {
	op := &control.StorageOperation{ID: "scan", Session: "s", Kind: "import", Ref: "data@1.0.0", Digest: strings.Repeat("a", 64), Path: "/private"}
	st := &control.State{Storage: map[string]*control.StorageOperation{"rent": op}}
	f := control.Fleet{"rent": {Session: "s"}, "other": {Session: "s"}}
	if scopedView(st, cluster.View{}, "other", f, true).Storage != nil || scopedView(st, cluster.View{}, "rent", f, false).Storage != nil ||
		scopedView(st, cluster.View{}, "rent", f, true).Storage != op {
		t.Fatal("wrong scope")
	}
	report := &control.StorageReport{ID: op.ID, Digest: strings.Repeat("b", 64), Size: 5}
	observeStorage(st, "other", "s", report)
	observeStorage(st, "rent", "s", &control.StorageReport{ID: "other"})
	if op.Result != nil {
		t.Fatal("foreign report acknowledged")
	}
	observeStorage(st, "rent", "s", report)
	if op.Result == nil || op.Result.Error == "" || op.Path != "" {
		t.Fatal("accepted unapproved digest")
	}
	report.Digest = op.Digest
	observeStorage(st, "rent", "s", report)
	if op.Result.Error == "" || len(st.Catalog.Versions) != 0 {
		t.Fatal("duplicate report changed catalog")
	}
	op.Result = nil
	observeStorage(st, "rent", "s", report)
	if op.Result.Error != "" || len(st.Catalog.Versions) != 0 {
		t.Fatal("a worker receipt alone cannot publish")
	}
	if text := safeStorageText("hello\x1b[2J\u202e"); strings.ContainsAny(text, "\x1b\u202e") {
		t.Fatal(text)
	}
}

func TestWorkerCleanupRecovery(t *testing.T) {
	for _, mode := range []string{"confirmed", "new-session", "failed", "unissued"} {
		t.Run(mode, func(t *testing.T) {
			s := newServer(t.TempDir(), config.Node{Machine: config.Machine{ID: "home"}}, "new")
			digest := strings.Repeat("a", 64)
			lock := control.Protection{ID: "delete", Ref: "demo@1.0.0", Verifier: "home", Boot: "old", Target: "rent", Keep: "home"}
			st := &control.State{}
			for _, id := range []string{"rent", "home"} {
				if err := st.Catalog.Register(id, lock.Ref, digest, 1, control.Replica{Origin: "manual"}); err != nil {
					t.Fatal(err)
				}
			}
			st.Catalog.Pruning = map[string]control.Protection{digest: lock}
			if mode == "unissued" {
				s.recoverCleanup(st)
				if len(st.Catalog.Pruning) != 0 || !st.Catalog.Available(lock.Ref, "rent") {
					t.Fatal("unused protection leaked")
				}
				return
			}
			op := &control.StorageOperation{ID: lock.ID, Session: "s", Kind: "delete", Ref: lock.Ref, Digest: digest}
			st.Storage = map[string]*control.StorageOperation{"rent": op}
			s.recoverCleanup(st)
			if st.Catalog.Pruning[digest] != lock || st.Catalog.Available(lock.Ref, "rent") {
				t.Fatal("lost active protection")
			}
			session := "s"
			report := &control.StorageReport{ID: op.ID}
			if mode == "new-session" {
				session = "next"
			}
			if mode == "failed" {
				report.Error = "failed"
			}
			observeStorage(st, "rent", session, report)
			observeStorage(st, "rent", "s", &control.StorageReport{ID: op.ID})
			if len(st.Catalog.Pruning) != 0 || !st.Catalog.Available(lock.Ref, "home") {
				t.Fatal("wrong keeper or stuck protection")
			}
			r, exists := st.Catalog.Versions[lock.Ref].Replicas["rent"]
			if mode == "confirmed" && exists || mode != "confirmed" && (!exists || r.Invalid == "") {
				t.Fatal("incorrect disposition", r)
			}
			if scopedView(st, cluster.View{}, "rent", control.Fleet{"rent": {Session: session}}, true).Storage != nil {
				t.Fatal("replayed command")
			}
		})
	}
}

func TestForgetRequiresConclusiveWorkerReportT79(t *testing.T) {
	for _, r := range []control.StorageReport{
		{Invalid: "missing"},
		{Integrity: packages.Missing},
		{Integrity: packages.Corrupted},
		{Integrity: "invalid", Invalid: "missing"},
		{Integrity: packages.Unknown, Invalid: "permission denied"},
	} {
		op := &control.StorageOperation{ID: "check", Session: "s", Kind: "verify"}
		st := &control.State{Storage: map[string]*control.StorageOperation{"rent": op}}
		r.ID = op.ID
		observeStorage(st, "rent", "s", &r)
		if op.Result == nil || op.Result.Integrity != packages.Unknown || op.Result.Invalid == "" {
			t.Fatalf("accepted inconclusive evidence %+v", r)
		}
	}
}

func TestEntryStorageScopeAndReceipts(t *testing.T) {
	const ref = "books@1.0.0"
	c := control.Catalog{}
	digest := strings.Repeat("a", 64)
	for _, node := range []string{"book", "other"} {
		if err := c.Register(node, ref, digest, 123, control.Replica{Origin: "link", Path: "/" + node}); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Register("book", "unrelated@1.0.0", digest, 123, control.Replica{Origin: "manual"}); err != nil {
		t.Fatal(err)
	}
	toDesk := &control.Transfer{ID: "send", Ref: ref, Digest: digest, Source: "book", Target: "desk", Job: "private"}
	c.Transfers = map[string]*control.Transfer{"send": toDesk, "other": {ID: "other", Ref: ref, Source: "desk", Target: "other"}}
	op := &control.StorageOperation{ID: "verify", Kind: "verify", Session: "current"}
	st := &control.State{Catalog: c, Jobs: map[string]*control.Job{"private": {ID: "private"}}, Storage: map[string]*control.StorageOperation{"book": op}}
	v := cluster.View{Active: map[string]cluster.Presence{"desk": {}, "other": {}}, Network: cluster.Network{Nodes: map[string]cluster.Participant{"desk": {Phase: cluster.Active, Role: cluster.Compute}}}}
	view := storageView(st, v, "book", "current")
	cat := view.State.Catalog
	if len(view.State.Jobs) != 0 || len(cat.Transfers) != 1 || cat.Transfers["send"].Job != "" || len(cat.Versions) != 1 || len(view.Peers) != 1 || len(cat.Versions[ref].Replicas) != 1 || cat.Versions[ref].Replicas["book"].Path != "/book" {
		t.Fatal("storage view included unrelated state or omitted the local source", view)
	}
	if view.Storage != op || storageView(st, v, "book", "").Storage != nil || storageView(st, v, "book", "stale").Storage != nil {
		t.Fatal("storage operation outside current poll")
	}
	if (storageReports{Transfer: "send"}).apply(st, "book", "current") || toDesk.Done || toDesk.Job != "private" {
		t.Fatal("source acknowledged its own transfer or changed unrelated state")
	}
	if !(storageReports{}).apply(st, "book", "next") || op.Result == nil || op.Result.Error == "" {
		t.Fatal("restart did not reconcile stale operation")
	}
}

func TestEntryCannotTransferWithUnconfirmedRegistration(t *testing.T) {
	// Model a restored registration with no heartbeat in the new term.
	for _, capable := range []bool{true, false} {
		n := control.Facts{StorageOps: capable, Session: "s"}
		n.Hardware.ID = "book"
		data, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		v := cluster.View{Active: map[string]cluster.Presence{"book": {Data: data}}, Network: cluster.Network{Nodes: map[string]cluster.Participant{"book": {Phase: cluster.Active, Role: cluster.Entry}}}}
		st := &control.State{}
		f, err := fleet(v, st)
		if err != nil || !f["book"].Ephemeral || f.Live("book") {
			t.Fatal("unexpected entry registration", f, err)
		}
		f["desk"] = control.Facts{Session: "desk"}
		const ref = "books@1.0.0"
		if err := st.Catalog.Register("book", ref, strings.Repeat("a", 64), 123, control.Replica{Origin: "import"}); err != nil {
			t.Fatal(err)
		}
		for _, node := range []string{"book", "desk"} {
			if _, err := st.Catalog.Request(ref, node, "", f); err == nil {
				t.Fatal("unconfirmed entry used in a transfer", node)
			}
		}
	}
}
