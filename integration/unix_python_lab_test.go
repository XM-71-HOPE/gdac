//go:build gdac_landlock_lab

package integration

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/runtime"
)

// Use real session paths. Only run in a disposable Worker lab with
// system CPython and uv. The Worker has virtual hardware.
func TestUnixPythonWorkerLab(t *testing.T) {
	if os.Getenv("GDAC_UNIX_LAB") != "1" || os.Getenv("GDAC_UNIX_PYTHON_LAB") != "1" {
		t.Skip("requires the disposable Python Worker lab")
	}
	r, node := unixRig(t, false)
	var report runtime.NativeReport
	if err := json.Unmarshal([]byte(r.cli("--json", "runtime", "setup", "native", "--dir", node)), &report); err != nil {
		t.Fatal(err)
	}
	if report.IPC != "private-shm" && report.IPC != "private-sockets" {
		t.Fatal("missing IPC policy")
	}
	for _, kind := range []string{"native", "venv"} {
		py := "/usr/bin/python3"
		if kind == "venv" {
			py = "python"
		}
		spec := r.file(kind+".toml", fmt.Sprintf(`name="python-%s"
[requires]
ram="128 MiB"
[environment]
runtime="%s"
[commands]
start='''
set -eu
cd "$GDAC_TMP"
cat > modes.py <<'END_MODES'
%s
END_MODES
exec %s -ISB modes.py %s > "$GDAC_OUTPUTS/report"
'''
`, kind, kind, pythonModes, py, report.IPC))
		id := strings.Fields(r.cli("submit", spec))[0]
		st := r.wait("v", func(s api.Status) bool {
			j := s.Jobs[id]
			return j != nil && j.Result != "" && j.Allocation == nil && j.Latest() != nil && j.Latest().Released
		})
		j := st.Jobs[id]
		report, err := os.ReadFile(node + "/work/outputs/" + id + "/report")
		t.Logf("%s\n%s", kind, report)
		if err != nil || !j.Started || j.Result != control.Succeeded || len(j.Attempts) != 1 || !strings.HasSuffix(string(report), "complete\n") {
			t.Log(r.cli("logs", id))
			t.Fatalf("unexpected Python probe result %s, report error %v", j.Result, err)
		}
	}
}

//go:embed testdata/unix_python.py
var pythonModes string
