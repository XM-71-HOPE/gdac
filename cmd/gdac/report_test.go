package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
	"github.com/rivo/uniseg"
)

func reportFixture() api.Status {
	st := api.Status{
		Leader: "fedodesk", Term: 4,
		Fleet: control.Fleet{"fedodesk": {Hardware: scheduler.Node{ID: "fedodesk", RAM: 64 * domain.GiB, GPUs: []domain.GPU{{UUID: "virtual-0", Model: "simulated", VRAM: 16 * domain.GiB}}}}},
		Jobs:  map[string]*control.Job{}, Plan: scheduler.Plan{Nodes: map[string]scheduler.NodePlan{"fedodesk": {}}},
	}
	for i, name := range []string{"tailnet-check", "train"} {
		id := []string{"8e66baf5", "b9055ae3"}[i] + strings.Repeat("0", 24)
		st.Jobs[id] = &control.Job{ID: id, Spec: domain.Spec{Name: name}, Result: control.Succeeded, Rank: domain.Rank{Priority: domain.Priority(10 - 9*i)}, Attempts: []*control.Attempt{{Node: "fedodesk", Released: true}}}
	}
	return st
}

func TestTerminalReports(t *testing.T) {
	st := reportFixture()
	var b bytes.Buffer
	r := &report{Writer: &b, width: 120, color: true}
	r.jobs(st, (jobQuery{scope: "all"}).ids(st, "", 0), fullReport)
	raw := b.String()
	plain := ansiStyle.ReplaceAllString(raw, "")
	if !strings.Contains(raw, "\x1b[32msucceeded") || !strings.Contains(plain, "Jobs (2)  2 succeeded") || !strings.Contains(plain, "unknown") || strings.Contains(plain, "Progress") || strings.Contains(plain, "Load") {
		t.Fatal(raw)
	}
	r.color = false
	b.Reset()
	r.jobs(st, (jobQuery{scope: "all"}).ids(st, "", 0), fullReport)
	if b.String() != plain {
		t.Fatal("color changed alignment", b.String())
	}
	b.Reset()
	r.jobs(st, (jobQuery{scope: "all"}).ids(st, "", 0), statReport)
	if b.String() != "2 jobs  2 succeeded\n" {
		t.Fatal(b.String())
	}
	b.Reset()
	r.jobs(st, (jobQuery{scope: "all"}).ids(st, "", 0), shortReport)
	if strings.Count(b.String(), "\n") != 2 || !strings.HasPrefix(b.String(), "  8e66baf5") || strings.Contains(b.String(), "Scheduler") {
		t.Fatal(b.String())
	}

	// A missing utilization sample and an unknown execution have different meanings.
	delete(st.Fleet, "fedodesk")
	for _, j := range st.Jobs {
		j.Result = ""
		j.Latest().Released = false
	}
	b.Reset()
	r.jobs(st, (jobQuery{scope: "all"}).ids(st, "", 0), fullReport)
	if !strings.Contains(b.String(), "2 unknown") || !strings.Contains(b.String(), "node offline") {
		t.Fatal(b.String())
	}
}

func TestReportWidths(t *testing.T) {
	st := dashboardFixture().view
	st.Jobs["b"].Problem = "test\x1b[2J\n" + strings.Repeat("long text 训练 ", 5)
	for _, w := range []int{32, 38, 80, 120} {
		var b bytes.Buffer
		r := &report{Writer: &b, width: w, color: true}
		r.jobs(st, (jobQuery{scope: "all"}).ids(st, "", 0), fullReport)
		list := ansiStyle.ReplaceAllString(b.String(), "")
		r.job(st, st.Jobs["a"])
		r.network(map[string]cluster.Participant{"a": {Phase: cluster.Active}}, fullReport)
		text := ansiStyle.ReplaceAllString(b.String(), "")
		if strings.Contains(text, "\x1b") || !strings.Contains(text, "Step 9") || !strings.Contains(text, "第二个 🐈") {
			t.Fatal(text)
		}
		for line := range strings.SplitSeq(text, "\n") {
			if uniseg.StringWidth(line) > w {
				t.Errorf("width %d, %q", w, line)
			}
		}
		if w >= 80 {
			columns := []int{}
			for line := range strings.SplitSeq(list, "\n") {
				for _, state := range []string{"running", "queued"} {
					if before, _, ok := strings.Cut(line, state); ok && strings.HasPrefix(line, "  ") {
						columns = append(columns, uniseg.StringWidth(before))
					}
				}
			}
			if len(columns) != 2 || columns[0] != columns[1] {
				t.Fatal(columns, text)
			}
		}
	}
}

func TestSummaryOptionsAndTemplates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GDAC_HOME", home)
	data, err := os.ReadFile("../../examples/job.toml")
	if err != nil {
		t.Fatal(err)
	}
	if err := changeTemplate(home, "train", data, nil); err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]string{"template list": "@train\n", "template list -s": "@train\n", "template list --short": "@train\n", "template list --shortstat": "1 template\n"} {
		var pipe bytes.Buffer
		if err := run(strings.Fields(line), nil, &pipe); err != nil || pipe.String() != want {
			t.Error(line, err, pipe.String())
		}
	}
	for _, line := range []string{"template list", "--json template list", "--json plan ../../examples/recovery.json"} {
		var b bytes.Buffer
		if err := run(strings.Fields(line), nil, &report{Writer: &b, width: 120, color: true}); err != nil {
			t.Fatal(line, err)
		}
		if strings.HasPrefix(line, "--json") {
			if !json.Valid(b.Bytes()) {
				t.Fatal(b.String())
			}
		} else if !strings.Contains(b.String(), "@train") || !strings.Contains(b.String(), "VRAM/GPU") {
			t.Fatal(b.String())
		}
	}
	for _, line := range []string{"template list --short --shortstat", "status --short JOB", "--json network list --shortstat"} {
		var b bytes.Buffer
		if err := run(strings.Fields(line), nil, &b); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Fatal(line, err)
		}
	}
}

func TestReportTemplateDiagnostics(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(home+"/templates", 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("[requires]\nram='1 GiB'\n[requires.gpu]\nvram='2 GiB'\n[commands]\nstart='true'\n")
	if err := os.WriteFile(home+"/templates/unnamed.toml", data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home+"/templates/broken.toml", []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := listTemplates(home, false, &report{Writer: &b, width: 120}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"@broken", "Invalid", "@unnamed", "(set --name)", "2 GiB"} {
		if !strings.Contains(b.String(), want) {
			t.Fatal(b.String())
		}
	}
}

func TestCommandHintForNodePath(t *testing.T) {
	const path = "/tmp/a 'quoted' root/$node"
	var b bytes.Buffer
	r := report{Writer: &b}
	r.startHint(path)
	line := strings.Split(b.String(), "\"")[1]
	words, err := splitWords(line)
	if err != nil || len(words) != 4 || words[3] != path {
		t.Fatal(words, err)
	}
}

func TestTerminalWaitsByNode(t *testing.T) {
	id := "abc12345000000000000000000000000"
	other := "abc12345100000000000000000000000"
	why := "desk: missing corpus; run transfer; rental: needs 32 GiB VRAM per GPU, largest GPU has 8 GiB"
	st := api.Status{
		Jobs: map[string]*control.Job{
			id:    {ID: id, Spec: domain.Spec{Name: "bench"}},
			other: {ID: other, Spec: domain.Spec{Name: "train"}},
		},
		Plan: scheduler.Plan{
			Waiting: map[string]string{id: why},
			Nodes:   map[string]scheduler.NodePlan{"desk": {}, "rental": {}},
		},
	}
	ids := []string{id, other}
	for _, w := range []int{32, 42, 72, 104, 134} {
		for _, view := range []string{"jobs", "job", "plan"} {
			var b bytes.Buffer
			r := &report{Writer: &b, width: w, color: true}
			switch view {
			case "jobs":
				r.jobs(st, ids, fullReport)
			case "job":
				r.job(st, st.Jobs[id])
			case "plan":
				r.plan(st.Plan)
			}
			body := ansiStyle.ReplaceAllString(b.String(), "")
			if view == "jobs" {
				list, diag, ok := strings.Cut(body, "Diagnostics")
				if !ok || strings.Contains(list, "missing corpus") || !strings.Contains(list, "train") || !strings.Contains(diag, id[:9]) || strings.Contains(diag, other[:9]) {
					t.Fatal(body)
				}
			} else if strings.Count(strings.Join(strings.Fields(body), ""), id) != 1 {
				t.Fatal(body)
			}
			plain := strings.Join(strings.Fields(body), " ")
			if !strings.Contains(plain, "missing corpus; run transfer") || !strings.Contains(plain, "needs 32 GiB VRAM per GPU, largest GPU has 8 GiB") {
				t.Fatal(body)
			}
			for line := range strings.SplitSeq(body, "\n") {
				if uniseg.StringWidth(line) > w || strings.Contains(line, "desk") && strings.Contains(line, "rental") {
					t.Fatalf("width %d, %s: %q", w, view, line)
				}
			}
		}
	}
	var b bytes.Buffer
	(&report{Writer: &b}).jobs(st, ids, fullReport)
	if !strings.Contains(b.String(), why) || strings.Contains(b.String(), "Diagnostics") {
		t.Fatal(b.String())
	}
	b.Reset()
	(&report{Writer: &b, width: 104}).jobs(st, ids, shortReport)
	if strings.Contains(b.String(), "missing") || strings.Count(b.String(), "\n") != 2 {
		t.Fatal(b.String())
	}
	st.Jobs[id].Problem = "desk: failed; rental: text from a hook"
	b.Reset()
	(&report{Writer: &b, width: 104}).job(st, st.Jobs[id])
	if !strings.Contains(b.String(), st.Jobs[id].Problem) || strings.Contains(b.String(), "missing") {
		t.Fatal(b.String())
	}
}

func TestTerminalReceiptsAndSections(t *testing.T) {
	st := reportFixture()
	j := st.Jobs["8e66baf5"+strings.Repeat("0", 24)]
	j.Result = ""
	j.Latest().Main.Phase = control.Running
	j.Spec.Name = "训练 🐈"
	var b bytes.Buffer
	r := &report{Writer: &b, width: 104, color: true}
	r.action(control.Action{Kind: "pause"}, j)
	if got := ansiStyle.ReplaceAllString(b.String(), ""); got != "Requested pause for 训练 🐈  ·  State running\n" {
		t.Fatal(got)
	}
	b.Reset()
	r.action(control.Action{Kind: "submit"}, j)
	if strings.Count(b.String(), j.ID) != 1 || !strings.Contains(b.String(), "gdac job "+j.ID) {
		t.Fatal(b.String())
	}
	b.Reset()
	r.job(st, j)
	wide := ansiStyle.ReplaceAllString(b.String(), "")
	if !strings.Contains(strings.Split(wide, "\n")[0], "Requirements") {
		t.Fatal(wide)
	}
	b.Reset()
	r.color = false
	r.job(st, j)
	if wide != b.String() {
		t.Fatal(b.String())
	}
	b.Reset()
	r.width = 36
	r.job(st, j)
	r.receipt("Updated 测试", [2]string{"Labels", "one, two, three, four, five, six\x1b[31m"})
	if !strings.Contains(b.String(), "\n\nRequirements\n") || strings.Contains(b.String(), "\x1b") {
		t.Fatal(b.String())
	}
	for line := range strings.SplitSeq(b.String(), "\n") {
		if uniseg.StringWidth(line) > r.width {
			t.Fatal(line)
		}
	}
}

func TestTerminalInventoryKeepsReplicaIdentity(t *testing.T) {
	rows := []reportRow{row("data@1.0.0", "desk"), row("data@1.0.0", "rental")}
	rows[0].note = "manifest mismatch"
	var b bytes.Buffer
	r := &report{Writer: &b, width: 104}
	r.inventory([]string{"Package", "Node"}, rows, 2)
	list, diag, ok := strings.Cut(b.String(), "Diagnostics")
	if !ok || strings.Contains(list, "mismatch") || !strings.Contains(list, "rental") || !strings.Contains(diag, "data@1.0.0  desk  manifest mismatch") {
		t.Fatal(b.String())
	}
}
