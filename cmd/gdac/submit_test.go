package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gdac/internal/domain"
)

func jobSpecForTest(t *testing.T, dir, request string, args ...string) domain.Spec {
	t.Helper()
	j, err := parseJobArguments(args)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := j.spec(dir, request)
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestScriptSource(t *testing.T) {
	for _, script := range []string{"--", "--help", "--details", "@train", " \n echo \"$PATH\" > outputs/x\n# 训练\t "} {
		s := jobSpecForTest(t, "", "secret-id", "submit", "--ram", "1GiB", "--", script)
		if s.Commands.Start != script || s.Name == "" || strings.Contains(s.Name, "secret-id") || strings.Contains(s.Name, "训练") || !s.Requires.GPU.IsZero() || s.Requires.RAM != domain.GiB {
			t.Fatal(s)
		}
		again := jobSpecForTest(t, "", "secret-id", "check", "--details", "--ram=1GiB", "--", script)
		if !reflect.DeepEqual(s, again) {
			t.Fatalf("check differs from submit: %+v", again)
		}
		if jobSpecForTest(t, "", "other", "submit", "--ram=1GiB", "--", script).Name == s.Name {
			t.Fatal("reused generated name")
		}
	}
	s := jobSpecForTest(t, "", "id", "submit", "--name", "my task", "--exclusive-node", "--ram", "1 GiB", "--", "true")
	if s.Name != "my task" || s.Requires.Scope() != domain.ExclusiveNode || !s.Requires.GPU.IsZero() {
		t.Fatal(s)
	}
}

func TestJobFlagOverlayT46(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	const doc = `name="original"
description="old"
require=["previous"]
when=["old:running"]
environment="test/env@1.2.3"
[commands]
start="echo original"
[requires]
ram="2GiB"
[requires.node]
id="other"
labels=["old"]
[requires.gpu]
count=2
vram="1GiB"
vendor="original"
model="original model"
labels=["old"]
exclusive="node"
[prefers.node]
labels=["old"]
[prefers.gpu]
labels=["old"]
[publish]
"test/a@1.0.0"="a"
`
	path := filepath.Join(dir, "templates", "train.toml")
	if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	s := jobSpecForTest(t, dir, "id", "submit", "--name", "train", "@train", "--description=",
		"--ram", "32GiB", "--node-id", "desk", "--node-labels", "red", "a,b", "--node-labels", "new",
		"--vram", "12GiB", "--gpu-cards", "top", "--gpu-cards", "bottom", "--gpu-same-model", "--gpu-vendor", "NVIDIA", "--gpu-model", "RTX 4090", "--gpu-labels", "fast", "cool",
		"--prefer-node-id", "lab", "--prefer-node-labels", "local", "--prefer-node-labels", "nvme",
		"--prefer-gpu-vendor", "vendor", "--prefer-gpu-model", "new model", "--prefer-gpu-labels", "one", "two",
		"--auto-transfer", "--exclusive", "--require", "prev:success", "--require", "other:start", "--when", "new:running", "--publish", "test/b@1.0.0=b")
	want := domain.Requirements{
		RAM: 32 * domain.GiB, Exclusive: domain.ExclusiveGPU, Node: domain.NodeMatch{ID: "desk", Labels: []string{"red", "a,b", "new"}},
		GPU: domain.GPURequest{VRAM: 12 * domain.GiB, Cards: []string{"top", "bottom"}, SameModel: true, GPUMatch: domain.GPUMatch{Vendor: "NVIDIA", Model: "RTX 4090", Labels: []string{"fast", "cool"}}},
	}
	pref := domain.Preference{Node: domain.NodeMatch{ID: "lab", Labels: []string{"local", "nvme"}}, GPU: domain.GPUMatch{Vendor: "vendor", Model: "new model", Labels: []string{"one", "two"}}}
	if !reflect.DeepEqual(s.Requires.Requirements, want) || !reflect.DeepEqual(s.Prefers, pref) {
		t.Fatalf("bad resource merge %+v", s)
	}
	if s.Name != "train" || s.Description != "" || !s.AutoTransfer || s.Commands.Start != "echo original" || s.Environment.Package != "test/env@1.2.3" ||
		!slices.Equal(s.Require, []string{"previous", "prev:success", "other:start"}) || !slices.Equal(s.When, []string{"old:running", "new:running"}) || len(s.Publish) != 2 {
		t.Fatal(s)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != doc {
		t.Fatal("template modified", err)
	}
	original := jobSpecForTest(t, dir, "id", "check", "--details", path)
	if original.Name != "original" || original.Requires.GPU.Count != 2 || original.Requires.GPU.Cards != nil {
		t.Fatal(original)
	}

	cards := strings.Replace(doc, "count=2", `cards=["top","bottom"]
same_model=true`, 1)
	if err := os.WriteFile(path, []byte(cards), 0600); err != nil {
		t.Fatal(err)
	}
	for flag, count := range map[string]domain.GPUCount{"all": domain.All, "2": 2} {
		s := jobSpecForTest(t, dir, "id", "check", "@train", "--gpu-count", flag, "--gpu-same-model=false")
		g := s.Requires.GPU
		if g.Cards != nil || g.Count != count || g.VRAM != domain.GiB || g.Model != "original model" || g.SameModel || g.Exclusive != domain.ExclusiveNode {
			t.Fatal(g)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != cards {
		t.Fatal("template modified", err)
	}
}

func TestInvalidJobArguments(t *testing.T) {
	for _, args := range [][]string{
		{}, {"f", "@t"}, {"f", "--", "echo hidden"}, {"--"}, {"--", ""}, {"--", "\t \n"}, {"--", "python3", "-V"}, {"--", "echo\x00"}, {"--", "\xff"},
		{"--ram", "1GiB"}, {"--node-labels", "first", "train.toml"}, {"--gpu-cards", "top", "--ram", "1GiB", "f"},
		{"f", "--node-labels", "--ram", "1GiB"}, {"f", "--gpu-cards", "top", "--gpu-cards"}, {"f", "--prefer-gpu-labels="},
		{"f", "--gpu-count", "all", "--gpu-cards", "top"}, {"f", "--gpu-cards", "top", "--gpu-count", "1"},
		{"f", "--ram", "1GiB", "--ram", "1GiB"}, {"f", "--exclusive", "--exclusive-node"}, {"f", "--details"}, {"f", "--gpu-same-model=no"},
		{"--node-id", "--", "echo hidden"}, {"f", "--node-label", "a"},
	} {
		if _, err := parseJobArguments(append([]string{"submit"}, args...)); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("unexpected result %q: %v", args, err)
		}
	}
	for _, flags := range []string{"", "--ram 0", "--ram x", "--ram 1 --exclusive", "--ram 1 --vram 0", "--ram 1 --gpu-count all", "--ram 1 --gpu-model x", "--ram 1 --prefer-gpu-labels a", "--ram 1 --vram 1 --gpu-count 0", "--ram 1 --vram 1 --gpu-count -1", "--ram 1 --vram 1 --gpu-cards a a", "--ram 1 --require a:bad", "--ram 1 --when a:closed", "--ram 1 --publish x@1.0.0=a --publish x@1.0.0=b"} {
		args := append([]string{"submit"}, strings.Fields(flags)...)
		j, err := parseJobArguments(append(args, "--", "echo hidden"))
		if err == nil {
			_, err = j.spec("", "key")
		}
		if err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("unexpected result for %q: %v", flags, err)
		}
	}
}

func TestMergeBeforeValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.toml")
	for _, tc := range []struct {
		doc   string
		flags []string
		valid bool
	}{
		{"commands.start='true'", nil, false},
		{"commands.start='true'\nrequires.gpu.count=2", []string{"--name", "n", "--vram", "1GiB"}, true},
		{"commands.start='true'\nrequires.gpu.count=2", []string{"--name", "n"}, false},
		{"name='n'\ncommands.start='true'\nrequires.bad=1", nil, false},
		{"name='n'\ncommands.start='true'\nrequires='bad'", nil, false},
		{"name='n'\ncommands.start='true'\n[requires.package.x]\nname='test/data'\nversion='1.0.0'", []string{"--publish", "test/data@1.0.0=x"}, false},
	} {
		if err := os.WriteFile(path, []byte(tc.doc), 0600); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"submit", path, "--ram", "1GiB"}, tc.flags...)
		j, err := parseJobArguments(args)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = j.spec("", "id"); (err == nil) != tc.valid {
			t.Errorf("unexpected validation for %+v: %v", tc, err)
		}
	}
}

func TestCommandBarScriptSubmission(t *testing.T) {
	const script = `printf "%s\n" "$PWD" > outputs/where`
	for _, verb := range []string{"submit", "check"} {
		d := dashboardFixture()
		typeKeys(&d, ":gdac "+verb+" --ram 1GiB --vram 1GiB --gpu-same-as self -- 'echo ok'\r")
		if !d.command.running || !slices.Contains(d.command.pending, "--gpu-same-as") {
			t.Fatal("same_as command rejected", d.command.pending)
		}
		d = dashboardFixture()
		typeKeys(&d, ":gdac --via box "+verb+" --ram 1GiB -- '"+script+"'\r")
		if !d.command.running || len(d.historyLines) != 0 || !slices.Equal(d.command.pending, []string{"--via", "box", verb, "--ram", "1GiB", "--", script}) {
			t.Fatalf("bad arguments or history: %q %q", d.command.pending, d.historyLines)
		}
		if strings.Contains(d.frame(120, 24), "printf") {
			t.Fatal("script in running heading")
		}
		d.finishCommand(commandResult{output: "ready"})
		if strings.Contains(d.frame(120, 24), "printf") {
			t.Fatal("script in result heading")
		}
		d.input('e')
		if !strings.Contains(string(d.command.text), script) {
			t.Fatal("edit lost the script")
		}
		for _, tail := range []string{"", "'  '", "python3 -V"} {
			args, err := commandArgs(verb + " --ram 1GiB -- " + tail)
			if err != nil {
				t.Fatal(err)
			}
			result := dashboardCommand(t.Context(), t.TempDir(), "", args, 80)
			if !result.failed || !strings.Contains(result.output, "one argument") {
				t.Fatal(result)
			}
		}
		topic, _ := lookupTopic(verb)
		for key := range jobFlags {
			if key == "--details" && verb == "submit" {
				continue
			}
			if !strings.Contains(topic.detail, key) {
				t.Errorf("missing %s in %s help", key, verb)
			}
		}
	}
	for input, want := range map[string]string{
		"gdac --via desk submit @job --gpu-ca": "gdac --via desk submit @job --gpu-cards ",
		"check --det":                          "check --details ",
		"submit --det":                         "submit --det",
		"submit --ram 1GiB -- --gpu-ca":        "submit --ram 1GiB -- --gpu-ca",
	} {
		var b commandBar
		b.setText(input)
		b.complete()
		if string(b.text) != want {
			t.Errorf("completion %q, expected %q", b.text, want)
		}
	}
}

func TestSameAsSourcesT90(t *testing.T) {
	dir := t.TempDir()
	s := jobSpecForTest(t, dir, "req", "submit", "--ram", "1GiB", "--vram", "2GiB", "--gpu-same-as", "self", "--", "echo training")
	if s.Requires.GPU.SameAs != "self" || describeSpec(s).count != "1" {
		t.Fatal(s)
	}
	data, err := specTOML(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(dir, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "templates", "run.toml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"check", "submit"} {
		s = jobSpecForTest(t, dir, "req", verb, "@run", "--name", "new")
		if s.Requires.GPU.SameAs != "self" {
			t.Fatal(s)
		}
		s = jobSpecForTest(t, dir, "req", verb, "@run", "--gpu-same-as", "@self")
		if s.Requires.GPU.SameAs != "@self" || s.Requires.GPU.Count != 0 || describeSpec(s).count != "ref" {
			t.Fatal(s)
		}
	}
}
