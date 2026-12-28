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
