package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gdac/internal/control"
	"gdac/internal/domain"
)

func fakeEditor(t *testing.T, body string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "edit draft")
	if err := os.WriteFile(file, []byte("set -eu\n"+body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GDAC_EDITOR", "sh '"+file+"'")
}

func TestDefaultEditor(t *testing.T) {
	for _, key := range []string{"GDAC_EDITOR", "VISUAL", "EDITOR"} {
		t.Setenv(key, "")
	}
	for _, tc := range []struct {
		key, value string
		want       []string
	}{
		{"EDITOR", "", []string{"vi"}},
		{"EDITOR", "nano", []string{"nano"}},
		{"VISUAL", "code --wait", []string{"code", "--wait"}},
		{"GDAC_EDITOR", "'/my editor' -f 'a;b' '$HOME'", []string{"/my editor", "-f", "a;b", "$HOME"}},
	} {
		t.Setenv(tc.key, tc.value)
		if got, err := editorArgs(); err != nil || !slices.Equal(got, tc.want) {
			t.Fatal(got, err)
		}
	}
	t.Setenv("GDAC_EDITOR", "vi '")
	if _, err := editorArgs(); err == nil {
		t.Fatal("invalid editor accepted")
	}
}

func TestJobEditorAndTemplates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GDAC_HOME", dir)
	t.Setenv("TMPDIR", dir)
	var out bytes.Buffer
	call := func(input string, args ...string) error {
		out.Reset()
		return run(args, strings.NewReader(input), &out)
	}
	fakeEditor(t, `test "$(stat -c %a "$1")" = 600
test "$(stat -c %a "$(dirname "$1")")" = 700
grep -q '^# GDAC job' "$1"
if grep -q '^name = ""' "$1"; then
  sed -i 's/^name = ""/name = "experiment"/' "$1"
  echo '# keep this comment' >> "$1"
else
  sed -i 's/^start = ""/start = "echo hello"/' "$1"
fi`)
	if err := call("s\ne\nt\ntrain\n", "new"); err != nil || !strings.Contains(out.String(), "commands.start is required") || !strings.Contains(out.String(), "Job preview") || !strings.Contains(out.String(), "Saved @train") {
		t.Fatal(err, out.String())
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "gdac-edit-*")); len(files) > 0 {
		t.Fatal("leftover editor files", files)
	}
	data, err := jobFile(dir, "@train")
	if err != nil || !bytes.Contains(data, []byte("# keep this comment")) {
		t.Fatal(err, string(data))
	}
	if err := call("", "template", "new", "@other"); err != nil {
		t.Fatal(err)
	}
	if err := call("", "template", "new", "other"); err == nil {
		t.Fatal("overwrote existing template")
	}
	if err := call("", "template", "copy", "@train", "copy"); err != nil {
		t.Fatal(err)
	}
	if err := call("", "template", "show", "copy"); err != nil || !bytes.Equal(out.Bytes(), data) {
		t.Fatal(err, out.String())
	}
	fakeEditor(t, `sed -i 's/experiment/another/' "$1"`)
	if err := call("q\n", "new", "@train"); err != nil || !strings.Contains(out.String(), "another") {
		t.Fatal(err, out.String())
	}
	if err := call("", "template", "edit", "copy"); err != nil {
		t.Fatal(err)
	}
	if err := changeTemplate(dir, "copy", nil, data); err == nil {
		t.Fatal("removed a newer version")
	}
	if err := call("", "template", "rm", "copy"); err != nil {
		t.Fatal(err)
	}
	if err := call("", "template", "list"); err != nil || out.String() != "@other\n@train\n" {
		t.Fatal(err, out.String())
	}
	for _, body := range []string{`echo "bad =" > "$1"`, `echo lost > "$1"; exit 1`, `ln -sf /dev/null "$1"`, `truncate -s 262145 "$1"`} {
		fakeEditor(t, body)
		if err := call("", "template", "edit", "train"); err == nil {
			t.Errorf("accepted %s", body)
		}
		after, err := jobFile(dir, "@train")
		if err != nil || !bytes.Equal(after, data) {
			t.Fatal("original lost", err)
		}
	}
}

func TestTemplateWriteBoundary(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	data, err := os.ReadFile("../../examples/job.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "@", "..", "../a", "a/b", "@@train"} {
		if changeTemplate(dir, name, data, nil) == nil {
			t.Fatal("accepted", name)
		}
	}
	if err := os.Symlink(other, filepath.Join(dir, "templates")); err != nil {
		t.Fatal(err)
	}
	if changeTemplate(dir, "train", data, nil) == nil {
		t.Fatal("write through linked folder")
	}
	if names, err := os.ReadDir(other); err != nil || len(names) > 0 {
		t.Fatal(err, names)
	}
	if commandConfirmation([]string{"template", "rm", "train"}) != "yes" {
		t.Fatal("missing confirmation")
	}
}

func TestReusedJobPreservesSpec(t *testing.T) {
	spec, err := domain.ParseSpec([]byte(`name = "run"
description = "模型 A 🧪\n# not a TOML comment\nseed = 17"
priority = 1
auto_transfer = true
can_preempt = false
preemptible = true
require = ["other:closed"]
when = ["service:running"]
environment = "envs/test@1.0.0"
[commands]
start = "echo 'hello'\n# part of script\necho 你好"
interrupt = "save"
resume = "resume"
[requires]
ram = "3 GiB"
[requires.gpu]
count = "all"
vram = "7 GiB"
exclusive = "gpu"
model = "RTX 4090"
[requires.package]
code = { name = "projects/train", version = "1.0.0" }
[prefers.node]
id = "box"
`))
	if err != nil {
		t.Fatal(err)
	}
	j := &control.Job{ID: "a", Spec: spec}
	for _, p := range []domain.Priority{domain.Max, domain.Min, 9007199254740993} {
		j.Priority = p
		want := spec
		want.Priority = p
		data, err := jobTOML(j)
		if err != nil {
			t.Fatal(err)
		}
		got, err := domain.ParseSpec(data)
		if err != nil || !reflect.DeepEqual(got, want) || j.Spec.Priority != 1 {
			t.Fatalf("changed spec: %v\n%s\n%+v", err, data, got)
		}
	}
}

func TestDashboardEditorFlow(t *testing.T) {
	d := dashboardFixture()
	d.home = t.TempDir()
	fakeEditor(t, `sed -i 's/^name = ""/name = "job"/; s/^start = ""/start = "true"/' "$1"`)
	typeKeys(&d, "n")
	if d.draft == nil || !d.draft.wantEdit {
		t.Fatal("missing editor")
	}
	if err := d.draft.editFile(context.Background()); err != nil {
		t.Fatal(err)
	}
	typeKeys(&d, "ttrain\r4")
	if d.draft != nil || d.selected != "@train" {
		t.Fatal(d.notice, d.selected)
	}
	typeKeys(&d, "ycopy\r")
	if d.selected != "@copy" {
		t.Fatal(d.notice, d.selected)
	}
	typeKeys(&d, "dno\r")
	if d.draft == nil || d.draft.problem == "" {
		t.Fatal("missing removal confirmation")
	}
	typeKeys(&d, "yes\r")
	if d.selected != "@train" {
		t.Fatal(d.selected)
	}
	typeKeys(&d, "\re")
	if d.draft == nil || d.draft.target != "" || !d.draft.wantEdit {
		t.Fatal("editing source template instead of a copy")
	}
	typeKeys(&d, "\x1be")
	if d.draft.target != "@train" || !d.draft.wantEdit {
		t.Fatal("missing edit")
	}
	typeKeys(&d, "\x1b:new @train\r")
	if d.command != nil || d.draft == nil || !d.draft.wantEdit {
		t.Fatal("command failed to open editor")
	}
	typeKeys(&d, "\x1b\r")
	a := typeKeys(&d, "s")
	if a == nil || a.Kind != "submit" || a.Spec.Name != "job" || a.RequestID == "" || typeKeys(&d, "s") != nil {
		t.Fatal(a)
	}
	d.draft.sending = false
	if retry := typeKeys(&d, "s"); retry == nil || retry.RequestID != a.RequestID {
		t.Fatal("request identity lost")
	}
}

func TestDashboardDraftLayout(t *testing.T) {
	d := dashboardFixture()
	d.home = t.TempDir()
	d.color = true
	for w := 24; w < 142; w++ {
		d.input('4')
		checkedRows(t, &d, w, 12)
		typeKeys(&d, "nname")
		checkedRows(t, &d, w, 12)
		typeKeys(&d, "\x1b1n")
		b := d.draft
		b.load([]byte("name = [\n"))
		if b.invalid == nil || !strings.Contains(b.invalid.Error(), "line ") {
			t.Fatal(b.invalid)
		}
		checkedRows(t, &d, w, 12)
		if a := typeKeys(&d, "s"); a != nil {
			t.Fatal("submitted invalid draft")
		}
		b.load([]byte(strings.NewReplacer(`name = ""`, `name = "hello"`, `start = ""`, `start = "echo 你好"`).Replace(starter)))
		if b.invalid != nil {
			t.Fatal(b.invalid)
		}
		d.input(keyEnd)
		checkedRows(t, &d, w, 12)
		checkedRows(t, &d, w, 29)
		d.input(27)
	}
}

func TestJobMenuReuse(t *testing.T) {
	d := actionFixture()
	d.home = t.TempDir()
	j := d.view.Jobs["a"]
	j.Result = "succeeded"
	j.Spec.Requires.RAM = 2 * domain.GiB
	j.Spec.Requires.GPU.VRAM = 4 * domain.GiB
	for _, option := range []actionKey{runAgain, duplicateJob, saveJobTemplate} {
		d.menu.selected = option
		if got := typeKeys(&d, "\r"); got != nil || d.draft == nil || d.draft.invalid != nil || d.draft.spec.Priority != j.Priority {
			t.Fatal("expected a local draft of the selected job", got, d.menu.err)
		}
		if d.draft.wantEdit != (option == duplicateJob) {
			t.Fatal(option)
		}
		if option == saveJobTemplate {
			typeKeys(&d, "reuse\r")
		} else {
			d.input(27)
		}
	}
	saved, err := jobFile(d.home, "@reuse")
	if err != nil || !strings.Contains(string(saved), "priority = 10") || j.Spec.Priority != 0 {
		t.Fatal(err, string(saved))
	}
	typeKeys(&d, "\x1b:new --from a\r")
	if d.draft == nil || !d.draft.wantEdit || d.draft.spec.Name != "CQA" {
		t.Fatal("missing history draft")
	}
}

func TestFailedSubmissionKeepsDraft(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GDAC_HOME", home)
	fakeEditor(t, `test -s "$1"`)
	var out bytes.Buffer
	// No credentials here. The operator can still save the work locally.
	if err := run([]string{"new", "../../examples/job.toml"}, strings.NewReader("s\n\nt\nlocal\n"), &out); err != nil || !strings.Contains(out.String(), "Saved @local") {
		t.Fatal(err, out.String())
	}
	if strings.Count(out.String(), "Job preview") != 1 || !strings.Contains(out.String(), "[e] Edit again") {
		t.Fatal("submission error buried by preview", out.String())
	}
}

func TestDraftErrorScroll(t *testing.T) {
	d := dashboardFixture()
	typeKeys(&d, "n")
	b := d.draft
	b.wantEdit = false
	b.problem = strings.Repeat("long name ", 12) + "already in use"
	var seen string
	for range 4 {
		seen += strings.Join(checkedRows(t, &d, 24, 12), "\n")
		d.input(keyPgDown)
	}
	if !strings.Contains(seen, "already in use") {
		t.Fatal("could not scroll to the end of the error", seen)
	}
	d.input('e')
	if !b.wantEdit || string(b.data) != starter {
		t.Fatal("edit lost the original draft")
	}
}

func TestCPUOnlyEditorT80(t *testing.T) {
	spec, err := domain.ParseSpec([]byte(`name="prep"
[requires]
ram="1 GiB"
[commands]
start="true"`))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := specTOML(spec)
	if err != nil || bytes.Contains(doc, []byte("[requires.gpu]")) {
		t.Fatal(string(doc), err)
	}
	got, err := domain.ParseSpec(doc)
	if err != nil || !reflect.DeepEqual(got, spec) || describeSpec(got).count != "0" {
		t.Fatal(got, err)
	}
}
