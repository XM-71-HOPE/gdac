package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gdac/internal/domain"
)

// This tests the CLI adapter contract without requiring a daemon or image.
// Real container execution needs a separate opt-in environment.
func TestDockerBindingsAndSessionReuse(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "trace")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("TRACE", trace)
	cli := `#!/bin/sh
echo "$*" >> "$TRACE"
case "$1" in
 create) printf '%064d\n' 1; echo created > "$TRACE.status" ;;
 start) echo running > "$TRACE.status" ;;
 inspect) cat "$TRACE.status" ;;
 stop) echo exited > "$TRACE.status" ;;
esac
`
	if err := os.WriteFile(dir+"/docker", []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	b := Backend{Root: dir, Node: "n"}
	env := domain.Environment{Runtime: "docker", Config: domain.EnvironmentConfig{Image: "test-image"}}
	if err := b.PrepareInstance(t.Context(), Instance{ID: "i", Job: "j", Env: env}); err != nil {
		t.Fatal(err)
	}
	open := func(id, gpu string) (Session, error) {
		return b.OpenSession("j", id, "i", "docker", map[string]string{"text": dir + "/text"}, []string{gpu})
	}
	a, err := open("a", "GPU-1")
	if err != nil {
		t.Fatal(err)
	}
	owner := trackTestScratch(t, b, a, "i")
	writeScratchValue(t, a.Tmp)
	writeScratchValue(t, a.Outputs)
	if err := os.Symlink(a.Outputs, a.Tmp+"/outside"); err != nil {
		t.Fatal(err)
	}
	cmd, err := execution(Command{Session: a, Script: "bash train.sh", Reason: "pause"})
	if err != nil || cmd.Args[len(cmd.Args)-1] != "bash train.sh" {
		t.Fatal(err, cmd)
	}
	if err := b.CloseSession(a); err != nil {
		t.Fatal(err)
	}
	if _, err := open("b", "GPU-2"); err == nil {
		t.Fatal("mismatched devices allowed")
	}
	c, err := open("b", "GPU-1")
	if err != nil || c.Container != a.Container || c.Tmp == a.Tmp {
		t.Fatal(err, c)
	}
	writeScratchValue(t, c.Tmp)
	checkScratchCleanup(t, b, a, owner)
	checkScratchValue(t, c.Tmp)
	checkScratchValue(t, c.Outputs)
	if b.CloseSession(a) == nil {
		t.Fatal("stale session closed a new attempt")
	}
	if err := b.CloseSession(c); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(trace)
	if err != nil || strings.Count(string(log), "create ") != 1 || !strings.Contains(string(log), "dst=/job/inputs/text,readonly") || !strings.Contains(string(log), "device=GPU-1") {
		t.Fatal(err, string(log))
	}
}
