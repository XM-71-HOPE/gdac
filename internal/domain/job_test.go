package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

const sample = `name="train"
priority="max"
[commands]
start="python inputs/code/train.py"
[requires]
ram="32 GiB"
[requires.gpu]
count="all"
vram="10 GiB"
same_model=true
[requires.package]
code={name="projects/train",version=">=1.2.0, <2.0.0"}
`

func TestTOMLAndVersions(t *testing.T) {
	v, err := ParseSpec([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	r := v.Requires.Packages["code"]
	if !r.Matches("1.10.0") || r.Matches("2.0.0") || r.Matches("1.1.9") || !v.Requires.GPU.SameModel || v.Priority != Max {
		t.Fatal(v)
	}
	for _, bad := range []string{
		sample + "unknown=1\n", strings.Replace(sample, "code=", "\"../escape\"=", 1),
		strings.Replace(sample, "[commands]", "[commands]\ninterrupt='x'", 1),
		strings.Replace(sample, "[commands]", "[commands]\nresume='x'", 1),
		strings.Replace(sample, "[commands]", "output='/tmp/job'\n[commands]", 1),
	} {
		if _, err := ParseSpec([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestJobDescription(t *testing.T) {
	const text = "  比较 CQA 🧪\n\tseed = 3  "
	spec, err := ParseSpec([]byte("description = \"\"\"" + text + "\"\"\"\n" + sample))
	if err != nil || spec.Description != text {
		t.Fatalf("multiline TOML description = %q, err = %v", spec.Description, err)
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || string(fields["description"]) != `"  比较 CQA 🧪\n\tseed = 3  "` {
		t.Fatalf("unexpected description JSON: %s (%v)", data, err)
	}
	spec.Description = ""
	data, err = json.Marshal(spec)
	if err != nil || strings.Contains(string(data), `"description"`) {
		t.Fatalf("empty description must be omitted: %s (%v)", data, err)
	}
}

func TestDescriptionValidation(t *testing.T) {
	limit := strings.Repeat("🧪", MaxDescriptionBytes/4)
	if _, err := ParseSpec([]byte("description = '" + limit + "'\n" + sample)); err != nil {
		t.Fatal("at byte limit", err)
	}
	for _, text := range []string{limit + "a", "\xff", "a\x00b", "\r", "\x1b[2J", "\x7f", "\u009b", "\u202e", "\u2066"} {
		if err := ValidateDescription(text); err == nil {
			t.Errorf("accepted invalid description starting with %.10q", text)
		}
	}
	for _, literal := range []string{`"\u001B[2J"`, `"\u202E"`, "123", "'" + limit + "a'"} {
		if _, err := ParseSpec([]byte("description = " + literal + "\n" + sample)); err == nil {
			t.Errorf("accepted invalid TOML description %.10q", literal)
		}
	}
}

func TestPreemptionOptions(t *testing.T) {
	options := "can_preempt = false\npreemptible = false\n"
	s, err := ParseSpec([]byte(options + sample))
	if err != nil || s.CanPreempt == nil || *s.CanPreempt || s.Preemptible == nil || *s.Preemptible {
		t.Fatal(s, err)
	}
	if _, err := ParseSpec([]byte(sample + "[preemption]\n" + options)); err == nil || !strings.Contains(err.Error(), "top level") {
		t.Fatal(err)
	}
}

func TestCPUOnlySpecT80(t *testing.T) {
	const job = `name="tokenize"
[commands]
start="tokenize"
[requires]
ram="8 GiB"
`
	s, err := ParseSpec([]byte(job + "exclusive='node'\n"))
	if err != nil || !s.Requires.GPU.IsZero() || s.Requires.Scope() != ExclusiveNode {
		t.Fatal(s, err)
	}
	wire, err := json.Marshal(s)
	if err != nil || strings.Contains(string(wire), `"gpu":{"vram"`) {
		t.Fatal(string(wire), err)
	}
	var restored Spec
	if err := json.Unmarshal(wire, &restored); err != nil || !restored.Requires.GPU.IsZero() || restored.Requires.Scope() != ExclusiveNode {
		t.Fatal(restored, err)
	}
	for _, tail := range []string{
		"exclusive='gpu'", "[requires.gpu]", "[requires.gpu]\ncount=0\nvram='1 GiB'",
		"[requires.gpu]\nvram='0 GiB'", "[prefers.gpu]\nvendor='nvidia'",
		"exclusive='node'\n[requires.gpu]\nvram='1 GiB'\nexclusive='gpu'",
	} {
		if _, err := ParseSpec([]byte(job + tail)); err == nil {
			t.Errorf("accepted invalid request %q", tail)
		}
	}
}

func TestEnvironmentAndOutputDeclarationsT81T83(t *testing.T) {
	for _, tail := range []string{
		"[publish]\n'data/pkg@1.0.0'='sub/dir'",
		"[environment]\nruntime='venv'\nwritable=false\n[environment.config]\npython='3.12'",
		"[environment]\npackage='envs/lab@1.0.0'\nwritable=false",
	} {
		if _, err := ParseSpec([]byte(sample + tail)); err != nil {
			t.Fatal(tail, err)
		}
	}
	for _, tail := range []string{
		"[publish]\n'data/pkg'='sub'",
		"[publish]\n'data/pkg@1.0.0'='.'",
		"[publish]\n'data/pkg@1.0.0'='sub/../other'",
		"[publish]\n'data/pkg@1.0.0'='/tmp/sub'",
		"[environment]\nruntime='native'\nwritable=false",
		"[environment]\nruntime='venv'\n[environment.config]\npython='/tmp/python3'",
		"[environment]\nruntime='venv'\n[environment.config]\npython='3.13.0'",
	} {
		if _, err := ParseSpec([]byte(sample + tail)); err == nil {
			t.Fatal("accepted", tail)
		}
	}
}
