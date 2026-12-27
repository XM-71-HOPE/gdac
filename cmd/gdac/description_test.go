package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"gdac/internal/control"
	"gdac/internal/domain"
)

func TestDescriptionEditor(t *testing.T) {
	d := actionFixture()
	j := d.view.Jobs["a"]
	const original = "  seed 17 🧪\n\tdetail\n"
	j.Spec.Description = original
	if a := typeKeys(&d, "d"); a != nil || d.draft == nil || !d.draft.wantEdit {
		t.Fatal("editor did not open")
	}
	b := d.draft
	fakeEditor(t, "test \"$(basename \"$1\")\" = description.txt\ntest \"$(stat -c %a \"$1\")\" = 600")
	if err := b.editFile(context.Background()); err != nil || b.preview != original {
		t.Fatal("changed whitespace or lost text", err, b.preview)
	}
	// A replacement open job can acquire the original display name.
	d.selected = "b"
	j.Spec.Name = "renamed"
	d.view.Jobs["b"].Spec.Name = "CQA"
	fakeEditor(t, "printf '目标\\r\\n# second line\\r\\n' > \"$1\"")
	if err := b.editFile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.preview != "目标\n# second line" || j.Spec.Description != original {
		t.Fatal(b.preview)
	}
	if a := typeKeys(&d, "t"); a != nil || b.prompt != "" {
		t.Fatal("description offered to save a partial template")
	}
	for _, size := range [][2]int{{24, 12}, {38, 24}, {80, 18}, {120, 28}} {
		frame := strings.Join(checkedRows(t, &d, size[0], size[1]), "\n")
		if !strings.Contains(frame, "e edit  s save") || strings.Contains(frame, "e edit  s submit") || !strings.Contains(frame, "目标") {
			t.Fatal(frame)
		}
	}
	a := typeKeys(&d, "s")
	if a == nil || a.Job != "a" || a.Spec != nil || a.Kind != "describe" || a.Description != b.preview || a.RequestID == "" || typeKeys(&d, "s") != nil {
		t.Fatal(a)
	}
	b.sending = false
	if retry := typeKeys(&d, "s"); retry == nil || retry.RequestID != a.RequestID {
		t.Fatal("retry changed request ID")
	}
}

func TestDescriptionDraftGuards(t *testing.T) {
	d := dashboardFixture()
	j := d.view.Jobs["a"]
	j.Spec.Description = "first"
	d.frame(80, 24)
	typeKeys(&d, ":describe CQA\r")
	b := d.draft
	if b == nil || b.descriptionID != j.ID || d.command != nil {
		t.Fatal("editor command was not intercepted")
	}
	fakeEditor(t, "printf '\\033[31m' > \"$1\"")
	if err := b.editFile(context.Background()); err != nil || b.invalid == nil || typeKeys(&d, "s") != nil {
		t.Fatal("accepted unsafe edit", err)
	}
	checkedRows(t, &d, 38, 22)
	fakeEditor(t, ": > \"$1\"")
	if err := b.editFile(context.Background()); err != nil || b.invalid != nil || b.title() != "Clear description" {
		t.Fatal(err, b.invalid)
	}
	if a := typeKeys(&d, "s"); a == nil || a.Kind != "describe" || a.Description != "" {
		t.Fatal(a)
	}
	b.sending = false
	typeKeys(&d, "\x1b")
	if d.draft != nil || j.Spec.Description != "first" {
		t.Fatal("discard changed live job")
	}
	j.Result = control.Succeeded
	if _, err := descriptionDraft(j); err == nil {
		t.Fatal("closed job was editable")
	}
	if reason := d.disabled(j, editDescription); reason == "" {
		t.Fatal("enabled edit action on closed job")
	}
	if err := run([]string{"describe", "name", strings.Repeat("x", domain.MaxDescriptionBytes+1)}, nil, new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Fatal(err)
	}
}

func TestDescriptionViews(t *testing.T) {
	d := dashboardFixture()
	j := d.view.Jobs["a"]
	const text = "Study 🧪\n第二组 CQA-17"
	j.Spec.Description = text
	opts, err := parseList([]string{"jobs", "--search", "第二组 cqa-17"}, false)
	if err != nil || !slices.Equal(opts.job.ids(d.view, opts.search, 0), []string{"a"}) {
		t.Fatal(opts, err)
	}
	typeKeys(&d, "/study\r")
	if !slices.Equal(d.ids(), []string{"a"}) {
		t.Fatal(d.ids())
	}
	for _, width := range []int{24, 38, 95, 125} {
		var buf bytes.Buffer
		r := &report{Writer: &buf, width: width}
		r.job(d.view, j)
		if !strings.Contains(buf.String(), "  Study 🧪\n  第二组 CQA-17\n") {
			t.Fatal(buf.String())
		}
		buf.Reset()
		r.jobs(d.view, d.ids(), shortReport)
		if strings.Contains(buf.String(), "Study") {
			t.Fatal("expanded compact output", buf.String())
		}
	}
	typeKeys(&d, "l")
	d.color = true
	if rows := strings.Join(checkedRows(t, &d, 120, 32), "\n"); !strings.Contains(rows, "Description") || !strings.Contains(rows, "第二组 CQA-17") {
		t.Fatal(rows)
	}
	j.Spec.Description = strings.Repeat("二🧪", 400)
	for _, width := range []int{24, 38, 96, 125} {
		checkedRows(t, &d, width, 22)
	}
	j.Spec.Description = ""
	var buf bytes.Buffer
	(&report{Writer: &buf}).job(d.view, j)
	if strings.Contains(buf.String(), "Description") {
		t.Fatal("empty section", buf.String())
	}
}
