package main

import (
	"bufio"
	"fmt"
	"regexp"
	"strings"
	"testing"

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
		Jobs:  map[string]*control.Job{"a": j, "b": {ID: "b", Spec: domain.Spec{Name: "第二个 🐈"}}},
		Fleet: control.Fleet{"box": {SampledAt: 1000, Hardware: n, Progress: map[string]string{"attempt": "Step 9"}}, "entry": {Hardware: scheduler.Node{Unavailable: "stale resource sample"}}},
		Plan:  scheduler.Plan{Nodes: map[string]scheduler.NodePlan{"box": {Peak: scheduler.Usage{RAM: 8 * gb, VRAM: map[string]domain.Bytes{"gpu-a": 12 * gb}}}}},
	}
	d := dashboard{view: st, members: map[string]cluster.Participant{"entry": {Phase: cluster.Active}}}
	d.recordSamples(st)
	return d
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
			0: {"Nodes", "Overview", " / "}, 1: {"Term", "Refresh"}, 4: {"running", "box", "Step"},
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
		sameColumn(t, after[4], panel[4], "running")
		d.input('j')
		next := checkedRows(t, &d, width, 24)
		for r, field := range map[int]string{3: "Job details", 4: "│", 5: "State", 6: "Progress", 7: "Node", 19: "State", 20: "Node"} {
			sameColumn(t, panel[r], next[r], field)
		}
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
	if d.scroll != 14 {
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
	for _, k := range "lvo123" {
		d.input(k)
	}
	if string(d.text) != "lvo123" || d.tab != jobsTab || d.details {
		t.Fatal("keys consumed by shortcuts")
	}
	d.text = []rune(strings.Repeat("训练🏁", 60))
	if !strings.Contains(checkedRows(t, &d, 51, 12)[9], "▏") {
		t.Fatal("lost cursor")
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
	before := checkedRows(t, &d, 96, 24)
	for _, field := range []string{"9.0", "24.0", "12.0", "38%"} {
		if !strings.Contains(before[4], field) {
			t.Fatalf("missing %s on %s", field, before[4])
		}
	}
	if !strings.Contains(before[9], "9%") || !strings.Contains(before[9], "RTX 4090") {
		t.Fatal(before[9])
	}
	n := d.view.Fleet["box"]
	n.Hardware.External.VRAM["gpu-a"] = 20 * domain.GiB
	*n.Hardware.GPUs[0].Utilization = 100
	d.recordSamples(d.view)
	key := cardKey{"box", "gpu-a"}
	if len(d.history[key].trend) != 1 {
		t.Fatal("duplicate sample")
	}
	n.SampledAt += 2000
	d.view.Fleet["box"] = n
	d.recordSamples(d.view)
	after := checkedRows(t, &d, 96, 24)
	for _, v := range []string{"24.0", "12.0"} {
		sameColumn(t, before[4], after[4], v)
	}
	if !strings.Contains(after[9], "100%") || !strings.Contains(after[9], "▁█") {
		t.Fatal(after[9])
	}
	n.Hardware.External = scheduler.Usage{}
	n.Hardware.GPUs[0].Utilization = nil
	n.Hardware.GPUs[0].Model = "simulated"
	d.view.Fleet["box"] = n
	d.recordSamples(d.view)
	rows := checkedRows(t, &d, 96, 24)
	if len(d.history) > 0 || strings.Contains(rows[4], "0%") || !strings.Contains(rows[4], "—") || !strings.Contains(rows[4], "12.0") {
		t.Fatal(rows[4])
	}
	top := checkedRows(t, &d, 51, 12)
	d.input(keyEnd)
	end := checkedRows(t, &d, 51, 12)
	if d.overviewTop == 0 || top[4] != end[4] || !strings.Contains(end[9], "CQA") || !strings.Contains(end[9], "8.0") {
		t.Fatal(end)
	}
}

func TestPortraitOverview(t *testing.T) {
	d := dashboardFixture()
	d.input('3')
	rows := checkedRows(t, &d, 38, 32)
	for row, want := range map[int]string{4: "VRAM 9.0", 9: "RTX 4090", 10: "9%", 11: "▁", 12: "12.0"} {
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
	if !strings.Contains(checkedRows(t, &d, 38, 32)[3], "Job details") || d.scroll != 0 {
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
