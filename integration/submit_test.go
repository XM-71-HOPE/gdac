package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
)

// T01, T14 and T46 share the actual client, voter and sandboxed runtime.
func TestScriptSubmissionT01T14T46(t *testing.T) {
	r := newRig(t, 1)
	r.wait("n0", func(s api.Status) bool { return s.Health["n0"].Readiness == "ready" })
	t.Setenv("GDAC_TEST_SUBMIT_ENV", "client-only")
	const script = "  mkdir outputs/artifact\npwd > outputs/where.txt\ntest -z \"$GDAC_TEST_SUBMIT_ENV\" || exit 1\nprintf '%s\\n' 'inline-marker  --ram' >> outputs/trace\n  "
	const publication = "test/script@1.0.0=artifact"
	r.cliExit(2, "--json", "check", "--ram", "1GiB", "--", "python3", "-V")
	r.cliExit(2, "--json", "check", "--ram", "1GiB", "--", "  ")
	r.cliExit(2, "--json", "check", "--ram", "1GiB", "--prefer-gpu-model", "simulated", "--", script)
	r.cliExit(1, "--json", "check", "--ram", "1GiB", "--vram", "1GiB", "--gpu-count", "2", "--", script)
	file := r.file("two.toml", `name="two"
[commands]
start="exit 1"
[requires.gpu]
count=2
`)
	r.cli("check", "--details", file, "--ram", "1GiB", "--vram", "1GiB", "--gpu-cards", "gpu0")
	r.cliExit(1, "check", file, "--ram", "1GiB", "--vram", "1GiB")

	// Any local execution of this dry run would leave a marker on the client.
	marker := r.dir + "/check-marker"
	if got := r.cli("--json", "check", "--details", "--ram", "1GiB", "--publish", publication, "--", "touch '"+marker+"'"); !strings.Contains(got, "ready") || strings.Contains(got, marker) {
		t.Fatal(got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("check ran the command", err)
	}
	if s := r.wait("n0", func(s api.Status) bool { return s.Leader != "" }); len(s.Jobs) != 0 {
		t.Fatal("check created jobs")
	}

	// The dry run cannot have reserved the same publication.
	args := []string{"--json", "--request-id", "script-once", "submit", "--ram", "1GiB", "--publish", publication, "--", script}
	var id, name string
	for range 2 {
		got := r.cli(args...)
		var j control.Job
		if err := json.Unmarshal([]byte(got), &j); err != nil || j.ID == "" || j.Spec.Name == "" || strings.Contains(got, "inline-marker") {
			t.Fatal("invalid receipt", got, err)
		}
		if id != "" && (id != j.ID || name != j.Spec.Name) {
			t.Fatal("retry changed job identity")
		}
		id, name = j.ID, j.Spec.Name
	}
	args[len(args)-1] = "echo changed-marker"
	if got := r.reject(args...); !strings.Contains(got, "request_id_conflict") || strings.Contains(got, "changed-marker") || strings.Contains(got, "inline-marker") {
		t.Fatal(got)
	}
	s := r.wait("n0", func(s api.Status) bool {
		j := s.Jobs[id]
		return j != nil && j.Result != "" && j.Latest() != nil && j.Latest().Released
	})
	j := s.Jobs[id]
	if len(s.Jobs) != 1 || j.Result != control.Succeeded || len(j.Attempts) != 1 || j.Spec.Commands.Start != script || !j.Spec.Requires.GPU.IsZero() || j.Spec.Requires.RAM != domain.GiB {
		t.Fatalf("unexpected job %+v", j)
	}
	for file, want := range map[string]string{"trace": "inline-marker  --ram\n", "where.txt": "/job\n"} {
		b, err := os.ReadFile(r.dir + "/deployment/nodes/n0/work/outputs/" + id + "/" + file)
		if err != nil || string(b) != want {
			t.Fatal(file, string(b), err)
		}
	}
}
