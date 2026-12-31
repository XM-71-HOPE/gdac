package main

import (
	"bufio"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
	"github.com/rivo/uniseg"
)

func TestDashboard(t *testing.T) {
	d := dashboard{view: api.Status{Leader: "node", Jobs: map[string]*control.Job{
		"h": {ID: "h", Spec: domain.Spec{Name: "训练\x1b[2J"}, Rank: domain.Rank{Priority: 10}},
		"l": {ID: "l", Spec: domain.Spec{Name: "second"}},
	}}}
	frame := d.frame(80, 24)
	if strings.Contains(frame, "\x1b[2J") || !strings.Contains(frame, "Jobs") || d.selected != "h" {
		t.Fatal(frame)
	}
	if len(strings.Split(frame, "\r\n")) != 24 {
		t.Fatal("invalid frame height")
	}
	for _, width := range []int{1, 3, 7, 20} {
		if uniseg.StringWidth(cell("📙章节 detail", width)) != width {
			t.Fatal(width)
		}
	}
	d.input('j')
	if a, _ := d.input('p'); a == nil || a.Job != "l" || a.Kind != "pause" {
		t.Fatal(a)
	}
	if a, _ := d.input('c'); a != nil {
		t.Fatal("cancel needs confirmation")
	}
	d.input('y')
	d.input('e')
	d.input('s')
	if a, _ := d.input('\r'); a == nil || a.Job != "l" || a.Kind != "cancel" {
		t.Fatal(a)
	}
	d.input('\t')
	if !strings.Contains(d.frame(78, 18), "Nodes") {
		t.Fatal("missing nodes tab")
	}
}

func dashboardFixture() dashboard {
	busy := 9
	const gb = domain.GiB
	n := scheduler.Node{
		ID: "box", RAM: 64 * gb,
		GPUs:     []domain.GPU{{Model: "RTX 4090", UUID: "gpu-a", VRAM: 24 * gb, Utilization: &busy}},
		External: scheduler.Usage{VRAM: map[string]domain.Bytes{"gpu-a": 9 * gb}, RAM: 11 * gb},
	}
	j := &control.Job{
		ID: "a", Spec: domain.Spec{Name: "CQA"}, Rank: domain.Rank{Priority: 10}, Intent: control.Run,
		Attempts:   []*control.Attempt{{ID: "attempt", Node: "box", Main: control.Command{Kind: "start", Phase: control.Running}}},
		Allocation: &scheduler.Allocation{VRAM: map[string]domain.Bytes{"gpu-a": 12 * gb}, RAM: 8 * gb},
	}
	st := api.Status{Leader: "box", Term: 9, Endpoints: map[string]string{"box": "https://box:123", "entry": "https://entry:123", "lost": "https://lost:123"},
		Health: map[string]api.NodeHealth{"box": {Presence: "online", Readiness: "ready"}, "entry": {Presence: "online"}, "lost": {Presence: "offline"}},
		Jobs:   map[string]*control.Job{"a": j, "b": {ID: "b", Spec: domain.Spec{Name: "第二个 🐈"}}},
		Fleet:  control.Fleet{"box": {SampledAt: 1000, Hardware: n, Progress: map[string]string{"attempt": "Step 9"}}, "entry": {Hardware: scheduler.Node{Unavailable: "stale resource sample"}}},
		Plan:   scheduler.Plan{Nodes: map[string]scheduler.NodePlan{"box": {Peak: scheduler.Usage{RAM: 8 * gb, VRAM: map[string]domain.Bytes{"gpu-a": 12 * gb}}}}},
	}
	d := dashboard{view: st, members: map[string]cluster.Participant{"entry": {Phase: cluster.Active}}}
	d.recordSamples(st)
	return d
}

func TestDashboardNodeRoles(t *testing.T) {
	d := dashboardFixture()
	d.members["box"] = cluster.Participant{Role: cluster.Worker, Phase: cluster.Active}
	d.members["entry"] = cluster.Participant{Role: cluster.Voter, Phase: cluster.Active, Compute: &cluster.Member{ID: "entry"}}
	d.view.Leader = "entry"
	f := d.view.Fleet["box"]
	f.Session, f.Policy = "lease", &control.NodePolicy{Revision: 7}
	d.view.Fleet["box"] = f
	if role, state := d.nodeStatus("entry"); role != "voter" || state != "online" || !strings.Contains(d.nodeReadOnly("entry"), "Voting-only") {
		t.Fatal("voting-only leader treated as compute", role, state)
	}
	if role, state := d.nodeStatus("box"); role != "worker" || state != "ready" || d.nodeReadOnly("box") != "" {
		t.Fatal("worker unavailable for editing", role, state)
	}
	if a := typeKeys(&d, "2\rj\r"); a == nil || a.Node == nil || a.Node.ID != "box" || a.Node.Backfill == nil || !*a.Node.Backfill || a.Node.Session != "lease" || a.Node.Revision != 7 {
		t.Fatal("worker toggle lost target or revision", a)
	}
}

var ansiStyle = regexp.MustCompile("\x1b\\[[0-9;]*m")

func checkedRows(t *testing.T, d *dashboard, width, height int) []string {
	t.Helper()
	frame := d.frame(width, height)
	if d.color {
		frame = ansiStyle.ReplaceAllString(frame, "")
	}
	rows := strings.Split(frame, "\r\n")
	if len(rows) != height {
		t.Fatalf("height %d, want %d", len(rows), height)
	}
	for i, r := range rows {
		if uniseg.StringWidth(r) != width-1 || strings.ContainsAny(r, "\x1b\r\n\t") {
			t.Fatalf("tab %d, %dx%d row %d has width %d: %q", d.tab, width, height, i, uniseg.StringWidth(r), r)
		}
	}
	return rows
}

func TestDashboardDimensions(t *testing.T) {
	d := dashboardFixture()
	d.view.Jobs["a"].Spec.Name = "中文\x1b[2J 🎓" + strings.Repeat("🔥", 40)
	d.view.Fleet["box"].Progress["attempt"] = "\t\x1b[2J\nStep 10"
	for _, width := range []int{24, 25, 28, 32, 37, 40, 48, 50, 51, 55, 65, 77, 78, 79, 80, 96, 120, 160} {
		for _, height := range []int{12, 17, 18, 24, 36} {
			for _, color := range []bool{false, true} {
				d.color = color
				for _, key := range []rune{'1', 'l', 'v', 'h', '2', 'l', 'v', 'h', '3'} {
					d.input(key)
					rows := checkedRows(t, &d, width, height)
					if !strings.Contains(strings.Join(rows[height-2:], ""), "q quit") {
						t.Fatal("clipped footer", rows[height-2:])
					}
				}
			}
		}
	}
}

func sameColumn(t *testing.T, before, after, field string) {
	t.Helper()
	column := func(row string) int {
		part, _, ok := strings.Cut(row, field)
		if !ok {
			t.Fatalf("missing %q in %q", field, row)
		}
		return uniseg.StringWidth(part)
	}
	if column(before) != column(after) {
		t.Fatalf("%q moved:\n%s\n%s", field, before, after)
	}
}

func TestDashboardAnchors(t *testing.T) {
	for _, width := range []int{80, 96, 120} {
		d := dashboardFixture()
		before := checkedRows(t, &d, width, 24)
		d.view.Term = 1000
		d.view.Leader = "a-very-long-node-name-1"
		j := d.view.Jobs["a"]
		j.Spec.Name = strings.Repeat("👋训练", 10)
		j.Priority = 999999
		j.Problem = "waiting for something"
		d.view.Fleet["box"].Progress["attempt"] = "Step 1000000 " + strings.Repeat("🐈", 30)
		for i := 0; i < 9; i++ {
			id := fmt.Sprint(i)
			d.view.Jobs[id] = &control.Job{ID: id}
		}
		after := checkedRows(t, &d, width, 24)
		for i, fields := range map[int][]string{
			0: {"Nodes", "Overview", " / "}, 1: {"Scheduler", "Refresh"}, 2: {"24h", "succeeded"}, 5: {"running", "box", "Step"},
			19: {"State", "running"}, 20: {"Node", "box"}, 22: {"Tab view", "q quit"},
		} {
			for _, field := range fields {
				sameColumn(t, before[i], after[i], field)
			}
		}
		if width >= 96 {
			sameColumn(t, before[20], after[20], "VRAM/GPU")
		}
		if width >= 120 {
			sameColumn(t, before[20], after[20], "Host RAM")
		}
		d.input('l')
		panel := checkedRows(t, &d, width, 24)
		sameColumn(t, after[5], panel[5], "running")
		d.input('j')
		next := checkedRows(t, &d, width, 24)
		for r, field := range map[int]string{4: "Job details", 5: "│", 6: "State", 7: "Reason", 8: "Description", 9: "Progress", 10: "Node", 19: "State", 20: "Node"} {
			sameColumn(t, panel[r], next[r], field)
		}
	}
}

func TestListHeadersAndMenuHints(t *testing.T) {
	for _, width := range []int{24, 38, 51, 56, 73, 80, 96, 120} {
		for _, color := range []bool{true, false} {
			d := dashboardFixture()
			d.color = color
			d.view.Leader = "fedodesk"
			d.view.Term = 5
			rows := checkedRows(t, &d, width, 29)
			if strings.Contains(rows[1], "Term") || !strings.Contains(rows[1], "Scheduler  fedodesk") ||
				!strings.Contains(rows[2], "24h") || rows[3] != strings.Repeat("─", width-1) ||
				!strings.Contains(rows[4], "NAME") || !strings.Contains(rows[28], "[Enter]") || strings.Contains(rows[28], "…") {
				t.Fatal("missing job heading, divider or menu", rows)
			}
			if width >= 51 {
				counter := "24h"
				if strings.Contains(rows[2], "Last 24h") {
					counter = "Last 24h"
				}
				if strings.Index(rows[1], "Refresh") != strings.Index(rows[2], counter) || !strings.Contains(rows[28], "[Enter] Job menu") {
					t.Fatal("misaligned status or missing job menu", rows)
				}
			}
			if width >= 96 {
				if strings.Index(rows[0], "3 Overview") != strings.Index(rows[1], "Refresh") {
					t.Fatal("status does not line up with tabs", rows[:3])
				}
				d.input('l')
				panel := checkedRows(t, &d, width, 29)
				rule, _, joint := strings.Cut(panel[3], "┬")
				body, _, divider := strings.Cut(panel[4], "│")
				if !joint || !divider || uniseg.StringWidth(rule) != uniseg.StringWidth(body) {
					t.Fatal("inspector not joined to divider", panel[3:5])
				}
				d.input('h')
			}
			d.input('2')
			nodes := checkedRows(t, &d, width, 29)
			if nodes[1] != rows[1] || !strings.Contains(nodes[28], "[Enter] Node menu") {
				t.Fatal("inconsistent node heading or menu", nodes)
			}
			d.input('3')
			if strings.Contains(d.frame(width, 29), "Term 5") {
				t.Fatal("internal scheduler revision leaked into Overview")
			}
		}
	}
}

func TestEmptyListMessages(t *testing.T) {
	for _, size := range [][2]int{{24, 12}, {38, 32}, {51, 18}, {120, 29}} {
		for _, color := range []bool{false, true} {
			d := dashboardFixture()
			d.home, d.color = t.TempDir(), color
			d.view.Jobs = nil
			check := func(title, hint string, create bool) {
				t.Helper()
				rows := checkedRows(t, &d, size[0], size[1])
				body := strings.Join(strings.Fields(strings.Join(rows, " ")), " ")
				if !strings.Contains(body, strings.TrimSpace(title+" "+hint)) ||
					strings.Contains(body, "n new") != create || strings.Contains(body, "Press n") != create {
					t.Fatalf("empty list %v: %s", size, body)
				}
				footer := strings.Join(rows[len(rows)-2:], " ")
				for _, key := range []string{"Enter", "select", "pause", "priority", "edit", "remove"} {
					if strings.Contains(footer, key) {
						t.Fatalf("inapplicable shortcut %q: %s", key, footer)
					}
				}
			}
			check("No jobs yet.", "Press n to create one.", true)
			d.view.Access = cluster.Viewer
			check("No jobs yet.", "", false)
			d.failedRefresh(api.ErrForbidden)
			check(accessDenied, "", false)
			d.input('4')
			check("No templates yet.", "Press n to create one.", true)
			d.offline, d.view.Access = "", cluster.Viewer
			d.input('2')
			check("No nodes available.", "", false)
		}
	}
}

func TestEmptyJobFilters(t *testing.T) {
	d := dashboardFixture()
	check := func(message string) {
		t.Helper()
		rows := checkedRows(t, &d, 24, 12)
		if got := strings.TrimSpace(rows[5]) + " " + strings.TrimSpace(rows[6]); got != message {
			t.Fatalf("got %q, want %q", got, message)
		}
	}
	d.query.scope = "closed"
	check("No closed jobs. Press a to show all.")
	d.query = jobQuery{node: "missing"}
	check("No matching jobs. Press f to filter.")
	d.query = jobQuery{}
	d.filter = "missing"
	check("No matching jobs. Press / to search.")
	d.filter = ""
	d.frame(24, 12)
	d.input('l')
	for _, j := range d.view.Jobs {
		j.Result = "succeeded"
	}
	check("No open jobs. Press a to show all.")
	d.input('a')
	if d.selected == "" {
		t.Fatal("expected history after switching to all jobs")
	}
}

func TestInspectorAutoTransfer(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		d := dashboardFixture()
		d.view.Jobs["a"].Spec.AutoTransfer = enabled
		node := d.view.Fleet["box"]
		node.DeclineAuto = enabled // Same stored bit, opposite meaning.
		d.view.Fleet["box"] = node
		d.details = true
		check := func(tab dashboardTab, want, neighbor string) {
			t.Helper()
			d.switchTab(tab)
			for _, width := range []int{24, 28, 38, 80, 120} {
				label := "Auto-transfer"
				if width == 24 {
					label = "Auto-tra…"
				}
				frame := strings.Join(checkedRows(t, &d, width, 56), "\n")
				aligned := fmt.Sprintf("  %-*s no", uniseg.StringWidth(label), neighbor)
				if !strings.Contains(frame, "  "+label+" "+want) || !strings.Contains(frame, aligned) {
					t.Fatalf("tab %d, width %d: want %s %s aligned with %s", tab, width, label, want, neighbor)
				}
			}
		}
		check(jobsTab, yes(enabled), "Started")
		check(nodesTab, yes(!enabled), "Sharing")
	}
}

func TestInspectorNavigation(t *testing.T) {
	d := dashboardFixture()
	d.frame(96, 24)
	d.input('l')
	if !strings.Contains(d.frame(96, 24), "Job details") {
		t.Fatal("no job panel")
	}
	d.input(keyPgDown)
	d.frame(96, 24)
	if d.scroll != d.page || d.page != 13 {
		t.Fatal(d.scroll)
	}
	d.input('v')
	if !strings.Contains(d.frame(96, 24), "Job JSON") || d.scroll != 0 {
		t.Fatal("no raw job")
	}
	d.input(keyEnd)
	d.frame(96, 24)
	if d.scroll == 0 {
		t.Fatal("end did not scroll")
	}
	d.input('j')
	if d.selected != "b" || d.scroll != 0 {
		t.Fatal("selection")
	}
	d.input('v')
	d.input('\t')
	if !strings.Contains(d.frame(96, 24), "Node details") || d.selected != "box" {
		t.Fatal("no node panel")
	}
	d.input(keyDown)
	narrow := d.frame(65, 24)
	if d.selected != "entry" || !strings.Contains(narrow, "Non-voting entry") || strings.Contains(narrow, "stale resource") || strings.Contains(narrow, "│") {
		t.Fatal(narrow)
	}
	d.input('v')
	if !strings.Contains(d.frame(96, 24), "Node JSON") {
		t.Fatal("no raw node")
	}
	d.input(27)
	d.input('o')
	if a, _ := d.input('c'); a != nil || d.prompt != "" {
		t.Fatal("job action on overview")
	}
	d.input('o')
	if d.selected != "entry" || d.details {
		t.Fatal("lost node selection")
	}
	d.input(keyBackTab)
	if d.selected != "b" {
		t.Fatal("lost job selection")
	}
	d.input('/')
	for _, k := range "lvo123HL" {
		d.input(k)
	}
	if string(d.text) != "lvo123HL" || d.tab != jobsTab || d.details {
		t.Fatal("keys consumed by shortcuts")
	}
	d.text = []rune(strings.Repeat("训练🏁", 60))
	if !strings.Contains(checkedRows(t, &d, 51, 12)[9], "▏") {
		t.Fatal("lost cursor")
	}
}

func TestDashboardTabShortcuts(t *testing.T) {
	d := dashboardFixture()
	d.home = t.TempDir()
	d.frame(80, 24)
	d.input('j')
	job := d.selected
	for _, step := range []struct {
		key  rune
		want dashboardTab
	}{
		{'L', nodesTab}, {'L', overviewTab}, {'L', templatesTab}, {'L', jobsTab},
		{'H', templatesTab}, {'H', overviewTab}, {'H', nodesTab}, {'H', jobsTab},
	} {
		action, quit := d.input(step.key)
		if action != nil || quit || d.tab != step.want {
			t.Fatalf("%c: got tab %d, want %d", step.key, d.tab, step.want)
		}
		if d.tab == jobsTab && d.selected != job {
			t.Fatal("lost job selection on return")
		}
	}
	typeKeys(&d, ":HL")
	if d.tab != jobsTab || d.command == nil || string(d.command.text) != "HL" {
		t.Fatal("tab shortcuts intercepted command input")
	}
}

func TestViewportAndDirtyRows(t *testing.T) {
	d := dashboardFixture()
	for i := 0; i < 20; i++ {
		id := fmt.Sprint(i)
		d.view.Jobs[id] = &control.Job{ID: id}
	}
	d.frame(96, 24)
	for i := 0; i < d.page-1; i++ {
		d.input('j')
	}
	if d.top != 0 {
		t.Fatal("viewport moved before the last row")
	}
	d.input('j')
	if d.top != 1 {
		t.Fatal("viewport did not scroll by one row")
	}
	d.input('2')
	d.input('1')
	if d.top != 1 {
		t.Fatal("lost viewport")
	}
	var s terminalScreen
	var b strings.Builder
	draw := func(frame string, w int) string {
		b.Reset()
		if err := s.draw(&b, frame, w, 2); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	draw("a\r\nb", 10)
	if draw("a\r\nb", 10) != "" || draw("a\r\nc", 10) != "\x1b[2;1Hc\x1b[K" || !strings.HasPrefix(draw("a\r\nc", 11), "\x1b[2J") {
		t.Fatal("incorrect screen update")
	}
	r := bufio.NewReader(strings.NewReader("\x1b[A\x1b[C\x1b[6~\x1b[Z\x1bq"))
	for _, want := range []rune{keyUp, keyRight, keyPgDown, keyBackTab, 27, 'q'} {
		if k, err := terminalKey(r, -1); k != want || err != nil {
			t.Fatalf("key %v, want %v", k, want)
		}
	}
}

func TestResourceOverview(t *testing.T) {
	d := dashboardFixture()
	d.input('o')
	before := checkedRows(t, &d, 120, 29)
	for _, field := range []string{"9.0", "24.0", "12.0", "38%"} {
		if !strings.Contains(before[3], field) {
			t.Fatalf("missing %s on %s", field, before[3])
		}
	}
	if !strings.Contains(before[8], "9%") || !strings.Contains(before[7], "RTX 4090") {
		t.Fatal(before[7:9])
	}
	n := d.view.Fleet["box"]
	n.Hardware.External.VRAM["gpu-a"] = 20 * domain.GiB
	*n.Hardware.GPUs[0].Utilization = 100
	d.recordSamples(d.view)
	key := cardKey{"box", "gpu-a"}
	if len(d.history[key].levels) != 1 {
		t.Fatal("duplicate sample")
	}
	n.SampledAt += 2000
	d.view.Fleet["box"] = n
	d.recordSamples(d.view)
	after := checkedRows(t, &d, 120, 29)
	for _, v := range []string{"24.0", "12.0"} {
		sameColumn(t, before[3], after[3], v)
	}
	if !strings.Contains(after[8], "100%") || !strings.Contains(after[12], "▄█") {
		t.Fatal(after[8:13])
	}
	n.Hardware.External = scheduler.Usage{}
	n.Hardware.GPUs[0].Utilization = nil
	n.Hardware.GPUs[0].Model = "simulated"
	d.view.Fleet["box"] = n
	d.recordSamples(d.view)
	rows := checkedRows(t, &d, 120, 29)
	if len(d.history[key].levels) != 1 || !d.history[key].planned || !strings.Contains(rows[7], "Planned VRAM") || !strings.Contains(rows[8], "Utilization") || !strings.Contains(rows[8], "—") || !strings.Contains(rows[3], "—") || !strings.Contains(rows[3], "12.0") {
		t.Fatal(rows[3])
	}
	top := checkedRows(t, &d, 51, 12)
	d.input(keyEnd)
	end := checkedRows(t, &d, 51, 12)
	if d.overviewTop == 0 || top[4] != end[4] || !strings.Contains(end[7], "CQA") || !strings.Contains(end[10], "8.0") {
		t.Fatal(end)
	}
}

func TestPortraitOverview(t *testing.T) {
	d := dashboardFixture()
	d.input('3')
	rows := checkedRows(t, &d, 38, 32)
	for row, want := range map[int]string{4: "9.0", 8: "RTX 4090", 9: "9%", 10: "▁", 11: "12.0", 12: "Dispatch"} {
		if !strings.Contains(rows[row], want) {
			t.Errorf("missing %q on %q", want, rows[row])
		}
	}
	d.view.Fleet["box"].Hardware.External.VRAM["gpu-a"] = 20 * domain.GiB
	updated := checkedRows(t, &d, 38, 32)
	sameColumn(t, rows[4], updated[4], "24.0")
	sameColumn(t, rows[4], updated[4], "12.0")
	d.input('1')
	d.input('l')
	d.input('d')
	if d.scroll != 1 {
		t.Fatal("mobile detail scrolling failed")
	}
	d.input('u')
	if !strings.Contains(checkedRows(t, &d, 38, 32)[4], "Job details") || d.scroll != 0 {
		t.Fatal("mobile detail panel missing")
	}
	d.input('h')
	d.view.Jobs["a"].Latest().Interrupted = "pause"
	d.input('c')
	for _, k := range "yes" {
		d.input(k)
	}
	if !strings.Contains(checkedRows(t, &d, 24, 12)[9], "Resume+cancel? yes>yes▏") {
		t.Fatal("missing cancellation warning or typed response")
	}
}

func TestDispatchShareAcrossTime(t *testing.T) {
	d := dashboardFixture()
	at := time.Unix(100, 0)
	// Two jobs on one GPU count once for GPU time, twice for byte claims.
	a := d.view.Jobs["a"]
	b := d.view.Jobs["b"]
	b.Attempts = []*control.Attempt{{Node: "box", Main: control.Command{Phase: control.Running}}}
	b.Allocation = &scheduler.Allocation{RAM: 8 * domain.GiB, VRAM: map[string]domain.Bytes{"gpu-a": 6 * domain.GiB}}
	d.observeDispatch(at)
	if metrics, span := d.dispatch.average(); span != 0 || metrics[0].text() != "—" {
		t.Fatal(metrics, span)
	}
	// Idle for the last second, with one extra node of identical capacity.
	a.Latest().Main.Phase = control.Exited
	b.Latest().Uncertain = "lost"
	d.view.Fleet["other"] = d.view.Fleet["box"]
	d.view.Health["other"] = d.view.Health["box"]
	d.observeDispatch(at.Add(2 * time.Second))
	d.observeDispatch(at.Add(3 * time.Second))
	m, span := d.dispatch.average()
	if span != 3*time.Second || m[0].text() != "50.0%" || m[1].text() != "37.5%" || m[2].text() != "12.5%" {
		t.Fatal(m, span)
	}
	// A long observation gap cannot be counted as either idle or busy time.
	d.observeDispatch(at.Add(15 * time.Second))
	if len(d.dispatch) != 1 {
		t.Fatal(d.dispatch)
	}
}

func TestDispatchWindowBoundary(t *testing.T) {
	w := dispatchWindow{
		{at: time.Unix(0, 0), metrics: [3]capacityShare{{1, 1}}},
		{at: time.Unix(3, 0), metrics: [3]capacityShare{{0, 1}}},
		{at: time.Unix(62, 0)},
	}
	m, span := w.average()
	if span != time.Minute || m[0].used != 1 || m[0].total != 60 {
		t.Fatal(m, span)
	}
}

// Synthetic telemetry only. This fixture never contacts a daemon or driver.
func multiCardDashboard() dashboard {
	const gb = domain.GiB
	d := dashboard{tab: overviewTab, view: api.Status{Leader: "lab-a", Term: 4,
		Health: map[string]api.NodeHealth{"portal": {Presence: "online"}},
		Fleet:  control.Fleet{"portal": {}}, Jobs: map[string]*control.Job{},
		Plan: scheduler.Plan{Nodes: map[string]scheduler.NodePlan{}}},
		members: map[string]cluster.Participant{"portal": {Phase: cluster.Active}}}
	type device struct {
		model              string
		total, used, claim int
	}
	hosts := []struct {
		id                 string
		total, used, claim int
		cards              []device
	}{
		{"lab-a", 128, 71, 64, []device{{"GeForce RTX 4090", 24, 21, 22}, {"GeForce RTX 4090", 24, 20, 22}}},
		{"lab-b", 64, 37, 32, []device{{"RTX 5060 Ti", 16, 12, 14}, {"RTX 4070", 12, 0, 0}}},
		{"lab-c", 256, 109, 96, []device{{"A100 80GB", 80, 58, 60}}},
	}
	for _, h := range hosts {
		n := scheduler.Node{ID: h.id, RAM: domain.Bytes(h.total) * gb, External: scheduler.Usage{RAM: domain.Bytes(h.used) * gb, VRAM: map[string]domain.Bytes{}}}
		peak := scheduler.Usage{RAM: domain.Bytes(h.claim) * gb, VRAM: map[string]domain.Bytes{}}
		for i, c := range h.cards {
			key := fmt.Sprint(i)
			n.GPUs = append(n.GPUs, domain.GPU{UUID: key, Model: c.model, VRAM: domain.Bytes(c.total) * gb, Utilization: new(int)})
			n.External.VRAM[key] = domain.Bytes(c.used) * gb
			peak.VRAM[key] = domain.Bytes(c.claim) * gb
		}
		d.view.Fleet[h.id] = control.Facts{Hardware: n, Progress: map[string]string{}}
		d.view.Health[h.id] = api.NodeHealth{Presence: "online", Readiness: "ready"}
		d.view.Plan.Nodes[h.id] = scheduler.NodePlan{Peak: peak}
	}
	job := func(name, node, card, progress string, vram, ram int) {
		j := &control.Job{ID: name, Spec: domain.Spec{Name: name}, Intent: control.Run}
		if node != "" {
			j.Attempts = []*control.Attempt{{Node: node, ID: name, Main: control.Command{Phase: control.Running}}}
			j.Allocation = &scheduler.Allocation{Attempt: name, VRAM: map[string]domain.Bytes{card: domain.Bytes(vram) * gb}, RAM: domain.Bytes(ram) * gb}
			d.view.Fleet[node].Progress[name] = progress
		}
		d.view.Jobs[name] = j
	}
	job("cqa-baseline", "lab-a", "0", "Step 6,840 / 12,000", 22, 32)
	job("cqa-replica", "lab-a", "1", "Step 6,720 / 12,000", 22, 32)
	job("image-batch", "lab-b", "0", "84 / 128 images", 14, 32)
	job("llm-eval", "lab-c", "0", "1,250 / 2,000", 60, 96)
	job("next-run", "", "", "", 0, 0)
	start := time.Date(2026, 12, 26, 21, 28, 0, 0, time.Local)
	for i := 0; i <= 60; i++ {
		at := start.Add(time.Duration(i) * time.Second)
		for _, h := range hosts {
			f := d.view.Fleet[h.id]
			f.SampledAt = at.UnixMilli()
			for k, g := range f.Hardware.GPUs {
				v := 87 + (i*7+k*3)%13
				switch h.id {
				case "lab-b":
					v = 12 + (i*5)%79
					if k == 1 {
						v = 0
					}
				case "lab-c":
					v = 52 + (i*3)%40
				}
				*g.Utilization = v
			}
			d.view.Fleet[h.id] = f
		}
		d.recordSamples(d.view)
		d.observeDispatch(at)
	}
	return d
}

func TestMultiCardOverview(t *testing.T) {
	d := multiCardDashboard()
	for _, width := range []int{24, 38, 51, 77, 78, 80, 92, 93, 94, 96, 110, 120, 160, 240} {
		for _, color := range []bool{true, false} {
			d.color = color
			rows := checkedRows(t, &d, width, 29)
			if width == 120 {
				for row, value := range map[int]string{
					2: "80.0%", 3: "156.0", 4: "448.0", 7: "HISTORY", 8: "GeForce RTX 4090", 10: "RTX 5060 Ti", 12: "A100 80GB",
					19: "portal", 26: "llm-eval",
				} {
					if !strings.Contains(rows[row], value) {
						t.Errorf("row %d missing %q: %s", row, value, rows[row])
					}
				}
			}
			if width >= 78 {
				checkOverviewColumns(t, rows)
			}
		}
	}
}

func checkOverviewColumns(t *testing.T, rows []string) {
	t.Helper()
	// Narrow desktops put scheduler details on their own line.
	if !strings.Contains(rows[1], "Dispatch") {
		rows = rows[1:]
	}
	sameColumn(t, rows[15], rows[22], "STATE")
	sameColumn(t, rows[7], rows[22], "VRAM")
	for _, word := range []string{"TOTAL", "PLAN PEAK"} {
		sameColumn(t, rows[2], rows[7], word)
		sameColumn(t, rows[7], rows[15], word)
	}
	column := func(line, text string) int {
		prefix, _, found := strings.Cut(line, text)
		if !found {
			t.Fatalf("missing %q in %q", text, line)
		}
		return uniseg.StringWidth(prefix)
	}
	for i, summary := range map[int]string{1: "60s avg", 6: "5 cards", 14: "3 ready", 21: "4 running   1 queued"} {
		if column(rows[i], summary) != column(rows[7], "#") {
			t.Errorf("summary moved off the second column: %s", rows[i])
		}
		left, group, ok := strings.Cut(rows[i], "┬")
		group, _, closed := strings.Cut(group, "┬")
		if !ok || !closed || !strings.Contains(group, " GiB ") {
			t.Fatalf("missing GiB group: %q", rows[i])
		}
		l, r, _ := strings.Cut(group, " GiB ")
		if l != r {
			t.Errorf("off-center unit: %s", rows[i])
		}
		firstTick := uniseg.StringWidth(left)
		lastTick := firstTick + 1 + uniseg.StringWidth(group)
		last, gap := "PLAN PEAK", 1
		if i == 21 {
			last, gap = " RAM", 2 // Match the separate column, not the tail of VRAM.
		}
		if firstTick != column(rows[7], "VRAM")-2 ||
			lastTick != column(rows[i+1], last)+len(last)+gap {
			t.Errorf("incorrect GiB span:\n%s\n%s", rows[i], rows[i+1])
		}
	}
	if strings.Contains(rows[15], "RAM LOAD") {
		sameColumn(t, rows[7], rows[15], "PEAK    ")
		if column(rows[7], "GPU LOAD HISTORY") != column(rows[15], "RAM LOAD") {
			t.Errorf("load columns disagree:\n%s\n%s", rows[7], rows[15])
		}
	}
}

func TestOverviewPanelScrolling(t *testing.T) {
	d := multiCardDashboard()
	for _, id := range []string{"lab-a", "lab-b", "lab-c"} {
		f := d.view.Fleet[id]
		for len(f.Hardware.GPUs) < 8 {
			f.Hardware.GPUs = append(f.Hardware.GPUs, domain.GPU{UUID: fmt.Sprint(len(f.Hardware.GPUs)), Model: "test card", VRAM: 16 * domain.GiB})
		}
		d.view.Fleet[id] = f
	}
	before := checkedRows(t, &d, 120, 29)
	if !strings.Contains(before[13], "1–5 / 24") || strings.Fields(before[8])[2] != "0" {
		t.Fatal(before[8:14])
	}
	d.input(keyPgDown)
	after := checkedRows(t, &d, 120, 29)
	if !strings.Contains(after[13], "6–10 / 24") || strings.Fields(after[11])[2] != "0" {
		t.Fatal(after[8:14])
	}
	for i := range before {
		if (i < 8 || i > 13) && before[i] != after[i] {
			t.Fatalf("row %d moved with GPU scroll", i)
		}
	}
	d.input(keyEnd)
	end := checkedRows(t, &d, 120, 29)
	if !strings.Contains(end[13], "20–24 / 24") || strings.Fields(end[12])[2] != "7" {
		t.Fatal(end[8:14])
	}
	d.input('\r')
	zoom := strings.Join(checkedRows(t, &d, 120, 29), "\n")
	if !strings.Contains(zoom, "6–24 / 24") || !strings.Contains(zoom, "Dispatch") || strings.Contains(zoom, "╭ Nodes") {
		t.Fatal(zoom)
	}
	d.input(27)
	if got := checkedRows(t, &d, 120, 29); strings.Join(got, "\n") != strings.Join(end, "\n") {
		t.Fatal("restoring lost last card")
	}
	d.input('n')
	d.input(keyEnd)
	d.input('a')
	d.input(keyHome)
	if d.panels.focus != claimsPanel || d.panels.windows[cardsPanel].top != 19 {
		t.Fatal(d.panels)
	}
	// Rotation and a disappearing node must not leave an invalid table offset.
	checkedRows(t, &d, 38, 32)
	delete(d.view.Fleet, "lab-c")
	checkedRows(t, &d, 120, 29)
	if d.panels.windows[cardsPanel].end() != 16 {
		t.Fatal(d.panels)
	}
}

func TestOverviewViewportResize(t *testing.T) {
	d := multiCardDashboard()
	for _, k := range []rune{'g', 'a', 'n'} {
		d.input(k)
		for _, sz := range [][2]int{{78, 20}, {80, 24}, {96, 24}, {100, 29}, {120, 29}} {
			d.color = true
			checkedRows(t, &d, sz[0], sz[1])
			d.input(k)
			d.input(keyEnd)
			small := checkedRows(t, &d, sz[0], sz[1])
			d.input('\r')
			large := checkedRows(t, &d, sz[0], sz[1])
			if !strings.Contains(large[len(large)-1], "q quit") {
				t.Fatal("clipped controls")
			}
			d.input('\r')
			back := checkedRows(t, &d, sz[0], sz[1])
			if strings.Join(small, "\n") != strings.Join(back, "\n") {
				t.Fatalf("lost position on %c at %v", k, sz)
			}
		}
	}
}

func TestGPUOrdinalsAndBackground(t *testing.T) {
	d := dashboardFixture()
	d.input('3')
	d.color = true
	for _, width := range []int{38, 78, 120} {
		frame := d.frame(width, 29)
		if !strings.Contains(frame, "GPU 0") {
			t.Fatal("missing first GPU", width)
		}
		for _, code := range ansiStyle.FindAllString(frame, -1) {
			if strings.Contains(code, "48;") && code != "\x1b["+activeTab+"m" {
				t.Fatalf("unexpected terminal background %q", code)
			}
		}
	}
	s := detailSheet{d: &d, width: 55}
	s.node("box")
	if !strings.Contains(strings.Join(s.lines, "\n"), "GPU 0") {
		t.Fatal("inspector did not start at zero")
	}
}

func TestViewerDashboardT72(t *testing.T) {
	d := dashboardFixture()
	d.view.Access = cluster.Viewer
	d.selected = "a"
	for _, k := range "prc+s" {
		if a, _ := d.input(k); a != nil || d.prompt != "" || d.notice != readOnlyNotice {
			t.Fatalf("unexpected viewer shortcut %q: %v %s", k, a, d.prompt)
		}
	}
	if d.disabled(d.view.Jobs["a"], viewLogs) != readOnlyNotice || d.nodeReadOnly("box") != readOnlyNotice {
		t.Fatal("viewer offered restricted actions")
	}
	d.input('/')
	if d.prompt != "Filter" {
		t.Fatal("viewer lost local filtering")
	}
}

func TestAccessChangedInDashboardT72(t *testing.T) {
	d := dashboardFixture()
	d.frame(100, 24)
	typeKeys(&d, "+")
	if d.prompt == "" {
		t.Fatal("missing priority prompt")
	}
	d.view.Access = cluster.Viewer
	if a := typeKeys(&d, "12\r"); a != nil || d.notice != readOnlyNotice {
		t.Fatal("stale edit allowed", a, d.notice)
	}
	d.notice = ""
	for _, w := range []int{24, 38, 70, 120} {
		frame := strings.Join(checkedRows(t, &d, w, 24), "\n")
		for _, s := range []string{"s submit", "p pause", "n new", "+ priority"} {
			if strings.Contains(frame, s) {
				t.Fatal("viewer offered", s, frame)
			}
		}
	}
	typeKeys(&d, ":new --from CQA\r")
	if d.draft != nil || d.command == nil || !strings.Contains(d.command.hint, "operator access required") {
		t.Fatal("editor offered a redacted job")
	}
	d.command = nil
	d.failedRefresh(fmt.Errorf("timeout"))
	if len(d.view.Jobs) == 0 || !strings.Contains(d.frame(120, 24), "Disconnected") {
		t.Fatal("lost cached view on a network outage")
	}
	d.failedRefresh(fmt.Errorf("%w: no access", api.ErrForbidden))
	if len(d.view.Jobs) != 0 || d.view.Access != cluster.None {
		t.Fatal("denied refresh kept previous access")
	}
	for _, w := range []int{24, 38, 70, 120} {
		frame := strings.Join(checkedRows(t, &d, w, 24), "\n")
		if !strings.Contains(frame, accessDenied) || strings.Contains(frame, "CQA") || strings.Contains(frame, "Disconnected") {
			t.Fatal("incorrect access banner", frame)
		}
	}
}

func TestPhoneAndRevocationT72(t *testing.T) {
	d := dashboardFixture()
	d.view.Access = cluster.Viewer
	d.selected = "a"
	d.input('+')
	if frame := d.frame(24, 12); !strings.Contains(frame, "read-only") {
		t.Fatal(frame)
	}
	d.query = jobQuery{scope: "closed", since: 30 * time.Minute}
	if frame := d.frame(24, 12); !strings.Contains(frame, "30m") || !strings.Contains(frame, "24h") {
		t.Fatal(frame)
	}
	for _, running := range []bool{true, false} {
		d.view.Access = cluster.Viewer
		d.command = &commandBar{running: true}
		result := commandResult{output: "old snapshot"}
		if !running {
			d.finishCommand(result)
		}
		d.failedRefresh(api.ErrForbidden)
		if running {
			d.finishCommand(result)
		}
		if d.command != nil || strings.Contains(d.frame(80, 24), "old snapshot") {
			t.Fatal("command survived revocation")
		}
	}
}
