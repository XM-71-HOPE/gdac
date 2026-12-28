package main

import (
	"strings"
	"testing"
)

func TestForgetConfirmationT78T79(t *testing.T) {
	var out strings.Builder
	var o commonOptions
	for _, answer := range []string{"", "yes\n", "rent\n", "forget"} {
		if _, err := o.confirmForget([]string{"rent"}, strings.NewReader(answer), &out); err == nil {
			t.Fatalf("accepted %q", answer)
		}
	}
	if id, err := o.confirmForget([]string{"rent"}, strings.NewReader("forget\n"), &out); err != nil || id != "rent" || !strings.Contains(out.String(), "may keep running") {
		t.Fatal(id, err, out.String())
	}
	for line, want := range map[string]string{
		"network forget rent":                             "forget",
		"network forget rent --yes":                       "forget",
		"package forget --broken --node rent":             "",
		"package forget --broken --node rent --apply":     "yes",
		"package forget data@1.0.0 --node rent":           "yes",
		"package forget data@1.0.0 --dry-run --node rent": "",
	} {
		if got := commandConfirmation(strings.Fields(line)); got != want {
			t.Errorf("%q, got %q, want %q", line, got, want)
		}
	}
	for _, bad := range []string{"--broken", "x@1.0.0", "--node a", "--node a --apply", "--node a --broken x@1.0.0", "--node a --broken --auto", "--node a --broken --apply --dry-run", "--node a --broken --unused-for 1d"} {
		if _, err := parseStorage(strings.Fields("forget " + bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}
