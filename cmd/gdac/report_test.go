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
	for line, want := range map[string]string{"templates": "@train\n", "templates -s": "@train\n", "templates --short": "@train\n", "templates --shortstat": "1 template\n"} {
		var pipe bytes.Buffer
		if err := run(strings.Fields(line), nil, &pipe); err != nil || pipe.String() != want {
			t.Error(line, err, pipe.String())
		}
	}
	for _, line := range []string{"templates", "template list", "--json templates", "--json plan ../../examples/recovery.json"} {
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
	for _, line := range []string{"templates --short --shortstat", "status --short JOB", "--json network --shortstat"} {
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
