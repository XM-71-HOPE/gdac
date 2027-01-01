package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Unix GPU support is intentionally a second, host-local grant. Only
// root on a real Worker can issue it, after configuring the CPU policy.
// Freeze it in both the Instance and the Attempt, including the idle
// sample. Python distributions use ordinary declared inputs.
type gpuPolicy struct {
	Version int          `json:"version"`
	CPU     nativePolicy `json:"cpu"`
	UUID    string       `json:"uuid"`
	IdleMiB int          `json:"idle_mib"`
}

const maxIdleMiB = 64

func (b Backend) gpuFile() string {
	return filepath.Join(filepath.Dir(b.Root), "runtime-native-gpu.json")
}

func (b Backend) gpuPolicy() (*gpuPolicy, error) {
	p, ok, err := readLocalPolicy[gpuPolicy](b.gpuFile())
	if err != nil || !ok {
		return nil, err
	}
	cpu, ok, err := b.nativePolicy()
	if err != nil {
		return nil, err
	}
	if !ok || !b.physicalWorker || p.Version != 1 || p.CPU != cpu || !fullNVIDIA.MatchString(p.UUID) || p.IdleMiB < 0 || p.IdleMiB > maxIdleMiB {
		return nil, errors.New("invalid or mismatched local Unix GPU grant")
	}
	return &p, nil
}

func (b Backend) checkGPUGrant(p *gpuPolicy) error {
	if b.gpuProblem != nil {
		return b.gpuProblem
	}
	if !b.physicalWorker || !b.native || p == nil || b.authorized == nil || *p != *b.authorized {
		return errors.New("Unix isolation has no GPU approval for this instance")
	}
	current, err := b.gpuPolicy()
	if err != nil {
		return err
	}
	if current == nil || *current != *p {
		return errors.New("local Unix GPU grant changed or disappeared")
	}
	return nil
}

func (b Backend) bindGPU(i *Instance, existing bool) error {
	if !i.NeedsGPU {
		if i.UnixGPU != nil {
			return errors.New("GPU binding on CPU-only instance")
		}
		return nil
	}
	if i.Env.Runtime != "" && i.Env.Runtime != "native" {
		return errors.New("Unix GPU requires Native")
	}
	if b.localGPU && gpuCandidate && !b.native && i.UnixGPU == nil {
		return nil
	}
	if !existing {
		i.UnixGPU = b.authorized
	}
	if err := b.checkGPUGrant(i.UnixGPU); err != nil {
		return err
	}
	if !i.Dedicated {
		return errors.New("Unix GPU requires exclusive GPU or node access")
	}
	return nil
}

func (b Backend) checkSessionGPU(s Session) error {
	if len(s.GPUs) == 0 && s.UnixGPU == nil {
		return nil
	}
	if !s.physicalCandidate() {
		return errors.New("expected one approved full GPU UUID on Native")
	}
	if s.UnixGPU == nil {
		if b.localGPU && !b.native && gpuCandidate {
			return nil
		}
		return errors.New("missing local Unix GPU authorization")
	}
	if s.IPC != s.UnixGPU.CPU.IPC || s.Node != s.UnixGPU.CPU.Node {
		return errors.New("inconsistent GPU session")
	}
	return b.checkGPUGrant(s.UnixGPU)
}

// A dedicated Worker must see exactly the approved GPU via both the
// device namespace and nvidia-smi. Do not guess the minor from ordinal 0.
func singleCard(nodes []string, want string) error {
	if len(nodes) != 1 || nodes[0] != want {
		return fmt.Errorf("Unix GPU requires exactly one visible NVIDIA card, expected %s", want)
	}
	return nil
}
func verifyGPUDevice(uuid string) error {
	devices, err := nvidiaMapping(os.DirFS("/"), uuid)
	if err != nil {
		return err
	}
	nodes, err := filepath.Glob("/dev/nvidia[0-9]*")
	if err != nil {
		return err
	}
	return singleCard(nodes, devices[0].path)
}

// Process attribution can be incomplete inside containers. Require the
// dedicated card to have no reported compute processes at all, plus a
// fresh memory sample back at its recorded idle baseline. Unknown data
// cannot authorize a handoff.
func idleSample(uuid, gpu, apps string, ceiling int) (int, error) {
	if !fullNVIDIA.MatchString(uuid) || ceiling < 0 || ceiling > maxIdleMiB {
		return 0, errors.New("invalid GPU idle policy")
	}
	row := strings.TrimSpace(gpu)
	f := strings.Split(row, ",")
	if len(f) != 3 || strings.ContainsAny(row, "\n\r") || strings.TrimSpace(f[0]) != uuid {
		return 0, errors.New("cannot confirm the single authorized GPU UUID")
	}
	switch strings.TrimSpace(f[2]) {
	case "Disabled", "[N/A]", "N/A":
	default:
		return 0, errors.New("Unix GPU requires a full NVIDIA device without MIG")
	}
	if strings.TrimSpace(apps) != "" {
		return 0, errors.New("dedicated GPU still has compute processes or incomplete process data")
	}
	used, err := strconv.ParseUint(strings.TrimSpace(f[1]), 10, 32)
	if err != nil {
		return 0, errors.New("no reliable GPU memory reading")
	}
	if used > uint64(ceiling) {
		return 0, fmt.Errorf("dedicated GPU uses %d MiB, waiting for at most %d MiB", used, ceiling)
	}
	return int(used), nil
}

// Look up the trusted driver tool before constructing the command.
// Setting cmd.Env alone does not affect exec.LookPath.
func nvidiaSMI() (string, error) {
	for _, bin := range []string{"/usr/bin/nvidia-smi", "/usr/local/nvidia/bin/nvidia-smi", "/usr/local/bin/nvidia-smi", "/bin/nvidia-smi"} {
		if info, err := os.Stat(bin); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return bin, nil
		}
	}
	return "", errors.New("missing nvidia-smi in system or NVIDIA binary directories")
}

func sampleIdle(ctx context.Context, uuid string, ceiling int) (int, error) {
	if err := verifyGPUDevice(uuid); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	smi, err := nvidiaSMI()
	if err != nil {
		return 0, err
	}
	query := func(arg string) (string, error) {
		cmd := exec.CommandContext(ctx, smi, arg, "--format=csv,noheader,nounits")
		cmd.Env = []string{"PATH=/usr/local/nvidia/bin:/usr/bin:/bin", "LC_ALL=C", "LD_LIBRARY_PATH=/usr/local/nvidia/lib64:/usr/local/nvidia/lib"}
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("GPU idle check %s: %w", arg, err)
		}
		return string(out), nil
	}
	apps, err := query("--query-compute-apps=gpu_uuid,pid")
	if err != nil {
		return 0, err
	}
	cards, err := query("--query-gpu=uuid,memory.used,mig.mode.current")
	if err != nil {
		return 0, err
	}
	return idleSample(uuid, cards, apps, ceiling)
}

// CheckDedicatedGPU runs at main admission and release, never for hooks
// that must be able to run while the main process owns the card.
func (b Backend) CheckDedicatedGPU(s Session) error {
	if s.UnixGPU == nil {
		return nil
	}
	if err := b.checkBinding(s); err != nil {
		return err
	}
	_, err := sampleIdle(context.Background(), s.UnixGPU.UUID, s.UnixGPU.IdleMiB)
	return err
}

func (b Backend) setupGPU(ctx context.Context, cpu nativePolicy, uuid string, r *NativeReport) error {
	existing, err := b.gpuPolicy()
	if err != nil {
		return err
	}
	if existing != nil {
		if uuid != "" && uuid != existing.UUID {
			return errors.New("refusing to replace the authorized GPU")
		}
		uuid = existing.UUID
	} else if uuid == "" {
		return nil
	}
	p := gpuPolicy{Version: 1, CPU: cpu, UUID: uuid}
	if existing != nil {
		p = *existing
	} else {
		idle, err := sampleIdle(ctx, uuid, maxIdleMiB)
		if err != nil {
			return err
		}
		p.IdleMiB = idle
	}
	if err := b.probeGPU(ctx, p, cpu.Pool.First); err != nil {
		return err
	}
	if existing == nil {
		if err := saveNativePolicy(b.gpuFile(), p); errors.Is(err, os.ErrExist) {
			if other, e := b.gpuPolicy(); e != nil || other == nil || *other != p {
				return errors.New("concurrent GPU configuration change")
			}
		} else if err != nil {
			return err
		} else {
			r.Changed = true
		}
	}
	r.GPU = p.UUID
	r.IdleMiB = &p.IdleMiB
	r.Diagnostics = append(r.Diagnostics, fmt.Sprintf("Dedicated Unix GPU, idle baseline %d MiB. Native only. Use an exclusive allocation, exec and one CUDA process. Setup does not run CUDA.", p.IdleMiB))
	return nil
}

func (b Backend) probeGPU(ctx context.Context, p gpuPolicy, uid uint32) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s := Session{Work: filepath.Dir(b.Root), Node: b.Node, Unix: &jobIdentity{uid, p.CPU.Pool.Read}, UnixGPU: &p, GPUs: []string{p.UUID}, Runtime: "native"}
	cmd, err := restrictedCommandContext(ctx, s, "probe-gpu")
	if err != nil {
		return err
	}
	cmd.Dir = "/"
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Unix GPU probe as UID %d: %w: %.512s", uid, err, out)
	}
	return nil
}
