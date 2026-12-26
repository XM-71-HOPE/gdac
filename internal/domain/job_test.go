package domain

import (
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
