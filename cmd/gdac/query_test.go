package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func queryFixture(now int64) dashboard {
	d := dashboardFixture()
	for i, row := range []struct {
		id      string
		outcome control.Outcome
		when    int64
	}{
		{"c", control.Failed, now - 1},
		{"d", control.Cancelled, now},
		{"e", control.Succeeded, now - recentWindow.Milliseconds()},
		{"f", control.Failed, 0},
		{"g", control.Succeeded, now - 1},
	} {
		d.view.Jobs[row.id] = &control.Job{
			ID: row.id, Spec: domain.Spec{Name: "archive-" + row.id},
			Rank: domain.Rank{Sequence: uint64(3 + i)}, Result: row.outcome, ClosedAt: row.when,
		}
	}
	d.view.Jobs["a"].Sequence = 1
	d.view.Jobs["b"].Sequence = 2
	d.view.Jobs["c"].Attempts = []*control.Attempt{{Node: "lost", Released: true}, {Node: "box", Released: true}}
	return d
}

func TestJobViews(t *testing.T) {
	now := int64(1_750_000_000_000)
	d := queryFixture(now)
	for _, tt := range []struct{ args, search, want string }{
		{"jobs", "", "ab"},
		{"jobs --all", "", "abdgcef"},
		{"jobs --node box", "", "a"},
		{"jobs --state running", "cqa", "a"},
		{"jobs --closed --node lost", "", ""},
		{"jobs --node box --all", "", "ac"},
		{"jobs --closed --sort closed -n 3", "", "dgc"},
		{"jobs --sort closed -n 1", "", "d"},
		{"jobs --closed --order asc", "", "ecgdf"},
		{"jobs --closed --sort submitted", "", "gfedc"},
		{"jobs --closed --sort priority", "", "cdefg"},
		{"jobs --since 24h", "", "dgc"},
		{"jobs --since 7d", "", "dgce"},
		{"jobs --all --state failed", "ARCHIVE", "cf"},
		{"jobs --since 24h --state failed", "", "c"},
		{"jobs --state cancelled", "", "d"},
		{"jobs -a --sort submitted --order asc -n 2", "", "ab"},
	} {
		opts, err := parseList(strings.Fields(tt.args), false)
		if err != nil {
			t.Fatal(tt.args, err)
		}
		if got := strings.Join(opts.job.ids(d.view, tt.search, now), ""); got != tt.want {
			t.Errorf("%s (%q) gave %q, want %q", tt.args, tt.search, got, tt.want)
		}
	}
	d.view.Jobs["d"].ClosedAt++
	s := summarizeJobs(d.view, now)
	if s.closed.total() != 2 || s.unknownTime != 1 || s.open.total() != 2 {
		t.Fatal("future, expired and undated results must stay out of recent totals", s)
	}
	delete(d.view.Fleet, "box")
	if got := (jobQuery{state: "unknown"}).ids(d.view, "", now); !slices.Equal(got, []string{"a"}) {
		t.Fatal("state must follow observed execution", got)
	}
}

func TestInvalidViewOptions(t *testing.T) {
	for _, cmd := range []string{
		"jobs --all --open", "jobs --closed --open", "jobs --state failed --open",
		"jobs --state running --closed", "jobs --state running --since 1d", "jobs --since 0", "jobs --sort closed --open",
		"jobs --since 1ns", "jobs --since -1h", "jobs --since 99999999999999999d",
		"jobs --sort name", "jobs --order reverse", "jobs -n 0", "jobs --state invalid",
		"jobs --node=", "jobs --short --shortstat", "nodes --role foobar", "nodes --state all", "nodes local",
	} {
		if _, err := parseList(strings.Fields(cmd), false); err == nil {
			t.Error("accepted", cmd)
		}
	}
	if _, err := parseList([]string{"jobs", "--short"}, true); err == nil {
		t.Fatal("mixed output formats")
	}
}

func TestListIDsRespectHiddenJobs(t *testing.T) {
	st := reportFixture()
	hidden := "8e66baf51" + strings.Repeat("0", 23)
	st.Jobs[hidden] = &control.Job{ID: hidden, Spec: domain.Spec{Name: "b9055ae3"}}
	label := listIDs(st.Jobs)
	for id, j := range st.Jobs {
		if got := label(id); got != shortID(st.Jobs, id) || len(got) != 9 {
			t.Errorf("%s shortened to %s", id, got)
		} else if resolved, err := control.ResolveJob(st.Jobs, got); err != nil || resolved != j {
			t.Errorf("label %s resolved to the wrong job", got)
		}
	}
}

func TestFleetViews(t *testing.T) {
	now := int64(1_750_000_000_000)
	d := queryFixture(now)
	d.members["lost"] = cluster.Participant{Role: cluster.Worker, Phase: cluster.Active}
	d.members["vote"] = cluster.Participant{Role: cluster.Voter, Phase: cluster.Active}
	d.view.Fleet["vote"] = d.view.Fleet["box"]
	d.view.Health["vote"] = api.NodeHealth{Presence: "online"}
	d.view.Health["spare"] = api.NodeHealth{Presence: "online", Readiness: "unavailable"}
	d.members["spare"] = cluster.Participant{Role: cluster.Worker, Phase: cluster.Active}
	d.view.Fleet["spare"] = control.Facts{Hardware: scheduler.Node{Unavailable: "stale sample", RAM: 1000 * domain.GiB}}
	d.view.Jobs["c"].Allocation = &scheduler.Allocation{}
	d.view.Jobs["c"].Latest().Released = false
	for _, tt := range []struct{ args, want string }{
		{"nodes", "box entry lost spare vote"}, {"nodes --state ready", "box"},
		{"nodes --role voter", "vote"}, {"nodes --state online", "entry vote"},
		{"nodes --presence online", "box entry spare vote"}, {"nodes --presence online --readiness unavailable", "spare"},
		{"nodes --role worker --state offline", "lost"}, {"nodes --state unavailable", "spare"},
	} {
		opts, err := parseList(strings.Fields(tt.args), false)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, n := range d.nodeRows(opts.node) {
			ids = append(ids, n.ID)
		}
		if strings.Join(ids, " ") != tt.want {
			t.Error(tt.args, ids)
		}
	}
	box, err := d.nodeDetail("box")
	if err != nil || box.Running != 1 || !slices.Equal(box.Jobs, []string{"a", "c"}) || box.GPUs != 1 {
		t.Fatal(box, err)
	}
	lost, err := d.nodeDetail("lost")
	if err != nil || lost.State != "offline" || lost.Facts != nil {
		t.Fatal(lost, err)
	}
	if _, err := d.nodeDetail("absent"); err == nil {
		t.Fatal("unknown node")
	}
	var b bytes.Buffer
	r := &report{Writer: &b, width: 99}
	r.overview(&d, fullReport, now)
	for _, marker := range []string{"4/5 online, 1 ready, 1 GPU", "64.0", "Last 24h (3)", "Open jobs (2)", "lost  offline", "stale sample", "unknown closure time", "jobs --state failed", "holding resources"} {
		if !strings.Contains(b.String(), marker) {
			t.Error(marker, b.String())
		}
	}
	if strings.Contains(b.String(), "archive-") {
		t.Fatal("status grew with job history")
	}
}

func TestDashboardFilter(t *testing.T) {
	d := queryFixture(time.Now().UnixMilli())
	check := func(want string) {
		t.Helper()
		if got := strings.Join(d.ids(), ""); got != want {
			t.Fatalf("%+v gave %q, want %q", d.query, got, want)
		}
	}
	check("ab")
	typeKeys(&d, "a")
	check("abdgcef")
	typeKeys(&d, "afjl")
	check("ab")
	typeKeys(&d, "\x1b")
	check("ab")
	typeKeys(&d, "fjl\r")
	check("cf")
	typeKeys(&d, "fjjje7d\r\r")
	check("c")
	typeKeys(&d, "fjjje\x150\r")
	if d.filters == nil || d.filters.err == "" || !d.filters.editing {
		t.Fatal("invalid duration was applied")
	}
	for _, w := range []int{24, 38, 40, 51, 73, 80, 96, 120} {
		for _, h := range []int{12, 15, 24} {
			for _, color := range []bool{true, false} {
				d.color = color
				checkedRows(t, &d, w, h)
			}
		}
	}
	typeKeys(&d, "\x1br\r")
	check("ab")
	typeKeys(&d, "a/ARCHIVE\r")
	check("dgcef")
	typeKeys(&d, "a")
	check("")
	typeKeys(&d, "/\x15\r")
	check("ab")
}

func TestNodeHeartbeatViews(t *testing.T) {
	d := dashboardFixture()
	d.view.Health["box"] = api.NodeHealth{Presence: "unconfirmed", Readiness: "unavailable", LastSeenAt: 10_000}
	d.recordSamples(d.view)
	f := d.fleetCapacity()
	if f.online != 1 || f.unconfirmed != 1 || f.ready != 0 || len(f.cards) != 0 || len(d.history) != 0 {
		t.Fatal("unconfirmed samples counted as ready", f)
	}
	n, err := d.nodeDetail("box")
	if err != nil || n.State != "unconfirmed" || n.LastSeenAt != 10_000 || !strings.Contains(n.Reason, "heartbeat") {
		t.Fatal(n, err)
	}
	j := d.view.Jobs["a"]
	if _, state, _ := jobLine(d.view, j); state != "unknown" || progress(d.view, j) != "unknown" || j.Status() != "running" {
		t.Fatal("display prediction leaked into job state")
	}
	opts, err := parseList([]string{"nodes", "--presence", "unconfirmed"}, false)
	if err != nil || len(d.nodeRows(opts.node)) != 1 {
		t.Fatal(opts, err)
	}
	for _, bad := range []string{"nodes --presence ready", "nodes --readiness online", "nodes --state ready --presence online"} {
		if _, err := parseList(strings.Fields(bad), false); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	d.tab = nodesTab
	for _, width := range []int{24, 38, 51, 65, 88, 132} {
		d.details = false
		rows := checkedRows(t, &d, width, 24)
		if !strings.Contains(rows[4], "unconfirmed") || width >= 38 && !strings.Contains(rows[4], "unavailable") {
			t.Fatal(rows[3:6])
		}
		d.details = true
		shown := strings.Join(checkedRows(t, &d, width, 24), "\n")
		if !strings.Contains(shown, "Last seen") || !strings.Contains(shown, "unconfirmed") {
			t.Fatal(shown)
		}
	}
	d.view.Health = nil
	if n, err := d.nodeDetail("box"); err != nil || n.State != "unconfirmed" || n.Readiness != "" || !strings.Contains(n.Reason, "Daemon") {
		t.Fatal("legacy registration was treated as fresh", n, err)
	}
}

func TestJobDiagnostics(t *testing.T) {
	if _, err := parseList([]string{"jobs", "--closed", "--state", "running"}, false); err == nil || strings.Contains(err.Error(), "--since") || !strings.Contains(err.Error(), "running") {
		t.Fatal(err)
	}
	for _, name := range []string{"job", "cancel"} {
		var buf bytes.Buffer
		if err := showHelp(&buf, []string{name}); err != nil || !strings.Contains(buf.String(), "@name") || !strings.Contains(buf.String(), "'#prefix'") {
			t.Fatal(name, err, buf.String())
		}
	}
	d := dashboardFixture()
	for scope, expected := range map[domain.Exclusive]string{domain.Shared: "shared", domain.ExclusiveNode: "node exclusive", domain.ExclusiveGPU: "gpu exclusive"} {
		var buf bytes.Buffer
		j := d.view.Jobs["a"]
		j.Spec.Requires.GPU.Exclusive = scope
		(&report{Writer: &buf}).job(d.view, j)
		if !strings.Contains(buf.String(), expected) {
			t.Fatal(buf.String())
		}
	}
}
