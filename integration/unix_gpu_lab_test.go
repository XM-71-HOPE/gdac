//go:build gdac_unix_lab

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/packages"
)

// This test is deliberately NOT part of a normal suite or the virtual
// CPU fixture. Only the operator of a disposable, idle GPU container
// should enable it. It never asks for more than one physical card.
func TestUnixApprovedGPUWorkerLab(t *testing.T) {
	approved := os.Getenv("GDAC_UNIX_APPROVED_GPU_LAB")
	if os.Getenv("GDAC_UNIX_LAB") != "1" || approved == "" {
		t.Skip("requires an explicit disposable physical GPU and full UUID")
	}
	if !regexp.MustCompile(`^GPU-[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`).MatchString(approved) {
		t.Fatal("expected a full NVIDIA UUID")
	}
	testPhysicalWorker(t, approved)
}
func testPhysicalWorker(t *testing.T, approved string) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	must(err)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "cuda-check"))
	must(err)
	// Only canonical numeric nvidia device names make it into the command.
	paths, err := filepath.Glob("/dev/nvidia[0-9]*")
	must(err)
	valid := regexp.MustCompile(`^/dev/nvidia(0|[1-9][0-9]*)$`)
	var cards []string
	for _, path := range paths {
		if !valid.MatchString(path) {
			t.Fatal("unexpected NVIDIA name")
		}
		st, err := os.Lstat(path)
		must(err)
		if st.Mode()&os.ModeCharDevice == 0 {
			t.Fatal("not a direct character device", path)
		}
		cards = append(cards, path)
	}
	if len(cards) != 1 {
		t.Fatal("this physical fixture requires exactly one GPU")
	}
	// The test harness still requires a disposable, idle GPU. Never authorize
	// a different device based on the Worker inventory or an environment index.
	out, err := exec.Command("nvidia-smi", "--query-gpu=uuid,memory.used,mig.mode.current", "--format=csv,noheader,nounits").Output()
	must(err)
	fields := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(fields) != 3 || strings.TrimSpace(fields[0]) != approved {
		t.Fatalf("expected just the approved GPU, got %q", out)
	}
	used, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
	must(err)
	if mode := strings.TrimSpace(fields[2]); used > 64 || mode != "Disabled" && mode != "[N/A]" && mode != "N/A" {
		t.Fatalf("expected a dedicated GPU with at most 64 MiB in use and MIG off, got %q", out)
	}
	out, err = exec.Command("nvidia-smi", "--query-compute-apps=gpu_uuid,pid", "--format=csv,noheader").Output()
	must(err)
	if strings.TrimSpace(string(out)) != "" {
		t.Fatal("GPU has active processes or an unrecognized process list")
	}
	r, node := unixRig(t, true)
	src := node + "/inbox/sample"
	file := src + "/cuda-check"
	must(os.WriteFile(file, data, 0700))
	must(os.Chown(file, -1, 45120))
	must(os.Chmod(file, 0750))
	m, err := packages.Scan(src)
	must(err)
	digest, _, err := m.Identify()
	must(err)
	r.cli("package", "link", src, "cuda-fixture@1.0.0", "--node", "w", "--expected-digest", digest)
	spec := r.file("gpu.toml", fmt.Sprintf(`name="physical-cuda"
[requires]
ram="512 MiB"
exclusive="gpu"
[requires.node]
id="w"
[requires.gpu]
vendor="nvidia"
count=1
vram="512 MiB"
[requires.package]
probe={name="cuda-fixture",version="1.0.0"}
[commands]
start="""
set -eu
test "$(id -u)" = 45101
test -z "${GDAC_CONTROLLER_SENTINEL:-}"
test "$(cat inputs/probe/value)" = linked
test "$(cat inputs/probe/../other)" = undeclared
if (echo bad >> inputs/probe/value) 2>/dev/null; then exit 22; fi
cd "$GDAC_TMP"
exec "$GDAC_INPUTS/probe/cuda-check" %s >"$GDAC_OUTPUTS/result"
"""
finalize="test -s outputs/result && echo finalized >> outputs/result"
`, strings.Join(cards, " ")))
	t.Log(r.cli("check", spec))
	before := r.wait("v", func(s api.Status) bool { return len(s.Fleet["w"].Hardware.GPUs) > 0 })
	if gpus := before.Fleet["w"].Hardware.GPUs; len(gpus) != 1 || gpus[0].UUID != approved {
		t.Fatal("expected only the approved GPU")
	}
	if len(before.Jobs) != 0 {
		t.Fatal("check enqueued a job")
	}
	id := strings.Fields(r.cli("submit", spec))[0]
	t.Log("submitted", id)
	st := r.wait("v", func(s api.Status) bool {
		j := s.Jobs[id]
		if p := s.Fleet["w"].Prepared[id]; p.Failed {
			t.Fatal("preparation failed:", p.Problem)
		}
		return j != nil && j.Result != "" && j.Latest() != nil && j.Latest().Released && j.Allocation == nil
	})
	job := st.Jobs[id]
	if job.Result != control.Succeeded || len(job.Attempts) != 1 || job.Latest().Node != "w" || len(job.Latest().GPUs) != 1 {
		t.Log(r.cli("job", id))
		t.Log("attempt evidence", job.Latest())
		if job.Latest() != nil {
			t.Log(r.cli("logs", id))
		}
		t.Fatal("expected exactly one successful physical GPU attempt")
	}
	uuid := job.Latest().GPUs[0]
	if uuid != approved {
		t.Fatal("unexpected GPU allocation", uuid)
	}
	// Cross-check the device reported by the child against the kernel
	// independently of the value passed in its environment.
	info, err := filepath.Glob("/proc/driver/nvidia/gpus/*/information")
	must(err)
	var path string
	for _, f := range info {
		buf, err := os.ReadFile(f)
		must(err)
		var gpu, minor string
		for line := range strings.SplitSeq(string(buf), "\n") {
			key, value, _ := strings.Cut(line, ":")
			switch strings.TrimSpace(key) {
			case "GPU UUID":
				gpu = strings.TrimSpace(value)
			case "Device Minor":
				minor = strings.TrimSpace(value)
			}
		}
		if gpu == uuid {
			path = "/dev/nvidia" + minor
		}
	}
	if !valid.MatchString(path) {
		t.Fatal("no independently verified GPU minor")
	}
	r.cli("job", "export", id, r.dir+"/export")
	actual, err := os.ReadFile(r.dir + "/export/result")
	must(err)
	expected := fmt.Sprintf("%s 42 uid=45101 device=%s\nfinalized\n", uuid, path)
	if string(actual) != expected {
		t.Fatalf("unexpected GPU result %q, expected %q", actual, expected)
	}
	_, err = packages.Check(src, digest)
	must(err)
	initial, ok := before.Fleet["w"].Hardware.External.VRAM[uuid]
	if !ok {
		t.Fatal("missing initial memory sample")
	}
	after := r.wait("v", func(s api.Status) bool {
		w := s.Fleet["w"]
		v, ok := w.Hardware.External.VRAM[uuid]
		return ok && w.SampledAt > st.Fleet["w"].SampledAt && v <= initial+64*domain.MiB
	})
	t.Logf("one released GPU attempt, VRAM before/after %d/%d MiB, export %s", initial/domain.MiB, after.Fleet["w"].Hardware.External.VRAM[uuid]/domain.MiB, actual)
}
