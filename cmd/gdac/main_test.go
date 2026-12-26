package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gdac/internal/scheduler"
)

func TestPlanExamples(t *testing.T) {
	var b bytes.Buffer
	if err := run([]string{"plan", "../../examples/recovery.json"}, nil, &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Simulation only", "Start inference", "Resume training", "Wait render", "gpu-0 16 GiB"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q: %s", want, &b)
		}
	}
	b.Reset()
	if err := run([]string{"plan", "--json", "../../examples/nested.json"}, nil, &b); err != nil {
		t.Fatal(err)
	}
	var p scheduler.Plan
	if err := json.Unmarshal(b.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Dispatches) != 1 || p.Dispatches[0].Interrupts["inference"] != "inference-1" {
		t.Fatal(p)
	}
}

func TestInvalidSnapshot(t *testing.T) {
	for _, s := range []string{`null`, `{"nodes":[]}{}`, `{"nodes":[],"commmand":"hello"}`, `{"nodes":[{}]}`} {
		var b bytes.Buffer
		if err := run([]string{"plan", "-"}, strings.NewReader(s), &b); err == nil || b.Len() != 0 {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestTemplates(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/templates", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/templates/train.toml", []byte("job"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("train.toml", dir+"/templates/link.toml"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := listTemplates(dir, false, &out); err != nil || out.String() != "@train\n" {
		t.Fatal(err, out.String())
	}
	for _, path := range []string{"@../train", "@link", "@"} {
		if _, err := jobFile(dir, path); err == nil {
			t.Fatal("accepted", path)
		}
	}
	data, err := jobFile(dir, "@train")
	if err != nil || string(data) != "job" {
		t.Fatal(err, string(data))
	}
}
