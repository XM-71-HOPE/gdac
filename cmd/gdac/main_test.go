package main

import (
	"bytes"
	"encoding/json"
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
