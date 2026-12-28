package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gdac/internal/control"
)

func TestCheckVerdicts(t *testing.T) {
	for _, tc := range []struct {
		results string
		want    int
	}{
		{"", 1}, {"blocked blocked", 1}, {"blocked unknown", 2}, {"unknown ready", 0}, {"transferable unknown", 0}, {"unrecognized", 2},
	} {
		p := control.PreflightReport{Nodes: map[string]control.NodeCheck{}}
		for _, result := range strings.Fields(tc.results) {
			p.Nodes[result] = control.NodeCheck{Result: result}
		}
		err := checkVerdict(p)
		if err != nil {
			err = checkError{err}
		}
		if code := exitCode(err); code != tc.want {
			t.Errorf("%v: got %d (%v)", tc, code, err)
		}
	}
	if err := checkVerdict(control.PreflightReport{}); err == nil || errors.Is(err, errNoMatch) {
		t.Fatal("legacy response treated as a completed check", err)
	}
}

func TestClientOptionsBeforeAccess(t *testing.T) {
	t.Setenv("GDAC_HOME", t.TempDir())
	for _, line := range []string{
		"--json --oops", "--json plan --oops", "plan --oops", "--json init", "--json logs train", "--json template show train",
		"--json template rm train", "--json network recover", "--json network invite", "--request-id id package pin pkg@1.0.0",
		"--request-id id network access book admin", "--request-id id check file", "--via a --via b package prune --apply --auto",
	} {
		var out bytes.Buffer
		err := run(strings.Fields(line), nil, &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "no such file") {
			t.Errorf("%s: %v stdout=%q", line, err, out.String())
		}
	}
	var out bytes.Buffer
	if err := run([]string{"--json", "--version"}, nil, &out); err != nil || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "revision") {
		t.Fatal(err, out.String())
	}
}
