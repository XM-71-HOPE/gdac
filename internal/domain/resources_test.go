package domain

import (
	"encoding/json"
	"testing"
)

func TestPriorityRoundTrip(t *testing.T) {
	for _, p := range []Priority{Min, -21, 0, 999, Max} {
		b, err := json.Marshal(p)
		var out Priority
		if err != nil || json.Unmarshal(b, &out) != nil || p != out {
			t.Fatalf("priority %d serialized as %s", p, b)
		}
	}
	if (Rank{Max, 10}).Compare(Rank{Max, 11}) >= 0 || (Rank{Min, 1}).Compare(Rank{0, 2}) <= 0 {
		t.Error("priority or FIFO comparison failed")
	}
}

func TestQuantities(t *testing.T) {
	for input, want := range map[string]Bytes{`"8 GiB"`: 8 * GiB, `"1024KiB"`: MiB, `1048576`: MiB} {
		var got Bytes
		if err := json.Unmarshal([]byte(input), &got); err != nil || got != want {
			t.Fatalf("%s: %s, %v", input, got, err)
		}
	}
	for _, input := range []string{`"-1 GiB"`, `"8589934592 GiB"`, `"1 GB"`, `null`, `1.5`} {
		var b Bytes
		if json.Unmarshal([]byte(input), &b) == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestInvalidGPURequestsT46(t *testing.T) {
	for _, input := range []string{
		`{"cards":["a"],"count":1}`, `{"cards":["a","a"]}`, `{"cards":[]}`, `{"count":0}`, `{"count":-1}`, `{"exclusive":"cuda:0"}`,
	} {
		req := Requirements{RAM: GiB, GPU: GPURequest{VRAM: GiB}}
		if json.Unmarshal([]byte(input), &req.GPU) == nil && req.Validate() == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestSameAsSyntaxT90(t *testing.T) {
	for _, ref := range []string{`""`, `null`, `false`, `123`, `" "`, `"@"`, `"@#id"`, `"j:start"`, `" n"`} {
		r := Requirements{RAM: GiB}
		if json.Unmarshal([]byte(`{"vram":1,"same_as":`+ref+`}`), &r.GPU) == nil && r.Validate() == nil {
			t.Fatal(ref)
		}
	}
	var r Requirements
	if json.Unmarshal([]byte(`{"ram":1,"gpu":{"same_as":"self"}}`), &r) == nil {
		t.Fatal("same_as cannot replace VRAM")
	}
}
