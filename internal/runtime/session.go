package runtime

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gdac/internal/identity"
)

func (b Backend) OpenSession(job, attempt, instance, kind string, inputs map[string]string, gpus []string) (Session, error) {
	if !identity.ValidName(job) || !identity.ValidName(attempt) || !identity.ValidName(instance) {
		return Session{}, errors.New("invalid job, attempt or instance ID")
	}
	for alias, path := range inputs {
		if !identity.ValidName(alias) || !filepath.IsAbs(path) {
			return Session{}, errors.New("invalid input mapping")
		}
	}
	s := Session{Job: job, Attempt: attempt, Node: b.Node, Inputs: inputs, GPUs: gpus, Runtime: kind,
		Instance: filepath.Join(b.Root, "instances", instance), Work: filepath.Join(b.Root, "sessions", attempt),
		Outputs: filepath.Join(b.Root, "outputs", job)}
	if kind == "venv" || b.localLab || b.native && kind != "docker" {
		inst, err := b.CheckInstance(instance, job)
		if err != nil {
			return Session{}, err
		}
		if inst.Env.Runtime != kind {
			return Session{}, errors.New("instance runtime changed")
		}
		s.Unix = inst.Unix
		if s.Unix != nil && b.native {
			policy, ok, err := b.nativePolicy()
			if err != nil {
				return Session{}, err
			}
			if !ok {
				return Session{}, errors.New("lost native Unix authorization")
			}
			s.IPC = policy.IPC
		}
		if inst.Base != "" {
			s.ReadOnly = true
			s.Instance = filepath.Join(b.Root, "bases", inst.Base)
		}
	}
	for _, dir := range []string{s.Work, s.Outputs} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Session{}, err
		}
	}
	if kind == "docker" {
		if err := s.openContainer(); err != nil {
			return Session{}, err
		}
	} else {
		s.Tmp = filepath.Join(s.Work, "tmp")
		if err := s.createScratch(); err != nil {
			return Session{}, err
		}
	}
	if s.Unix != nil {
		if len(s.GPUs) != 0 && (!b.localGPU || !s.physicalCandidate()) {
			return Session{}, errors.New("Unix isolation candidate has no GPU approval")
		}
		if err := b.mapSession(s); err != nil {
			return Session{}, err
		}
	}
	return s, nil
}

func (s Session) variables(reason string) []string {
	path := "/usr/local/bin:/usr/bin:/bin"
	v := []string{"GDAC_JOB_ID=" + s.Job, "GDAC_ATTEMPT_ID=" + s.Attempt, "GDAC_NODE_ID=" + s.Node,
		"GDAC_JOB_DIR=/job", "GDAC_INPUTS=/job/inputs", "GDAC_OUTPUTS=/job/outputs", "GDAC_TMP=/job/tmp",
		"CUDA_VISIBLE_DEVICES=" + strings.Join(s.GPUs, ","), "TMPDIR=/job/tmp", "GDAC_PROGRESS=/job/tmp/progress"}
	if reason != "" {
		v = append(v, "GDAC_INTERRUPT_REASON="+reason)
	}
	if s.Runtime == "venv" {
		env := filepath.Join(s.Instance, "venv")
		path = env + "/bin:/gdac-tools:" + path
		v = append(v, "VIRTUAL_ENV="+env, "UV_PROJECT_ENVIRONMENT="+env)
	}
	if s.Runtime != "docker" {
		v = append(v, "PATH="+path, "HOME=/job/tmp", "LANG=C.UTF-8")
	}
	return v
}

func baseArgs() []string {
	args := []string{"--unshare-pid", "--as-pid-1", "--unshare-ipc", "--cap-drop", "ALL",
		"--ro-bind", "/usr", "/usr", "--ro-bind", "/bin", "/bin", "--ro-bind", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64", "--ro-bind", "/sys", "/sys",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/dev/shm",
		"--dir", "/job", "--dir", "/job/inputs", "--chdir", "/job"}
	for _, name := range []string{"hosts", "resolv.conf", "nsswitch.conf", "passwd", "group", "ld.so.cache", "localtime", "ssl/certs", "pki/ca-trust", "pki/tls/certs"} {
		args = append(args, "--ro-bind-try", "/etc/"+name, "/etc/"+name)
	}
	return args
}

func mounts(s Session) []string {
	args := []string{"--bind", s.Outputs, "/job/outputs", "--bind", s.Tmp, "/job/tmp"}
	for _, alias := range slices.Sorted(maps.Keys(s.Inputs)) {
		args = append(args, "--ro-bind", s.Inputs[alias], "/job/inputs/"+alias)
	}
	return args
}

func execution(c Command) (*exec.Cmd, error) {
	s := c.Session
	if s.Unix != nil {
		return restrictedCommand(s, "execute")
	}
	if s.Runtime == "docker" {
		args := []string{"exec", "-i", "--workdir", "/job"}
		for _, v := range s.variables(c.Reason) {
			args = append(args, "-e", v)
		}
		return exec.Command("docker", append(args, s.Container, "/gdac-init", "__inner", c.Script)...), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := append(baseArgs(), mounts(s)...)
	args = append(args, "--ro-bind", exe, "/gdac-init")
	if s.Runtime == "venv" {
		env := filepath.Join(s.Instance, "venv")
		bind := "--bind"
		if s.ReadOnly {
			bind = "--ro-bind"
		}
		args = append(args, bind, env, env)
		if uv, err := exec.LookPath("uv"); err == nil {
			args = append(args, "--ro-bind", uv, "/gdac-tools/uv")
		}
	}
	devices, err := devicesFor(s.GPUs)
	if err != nil {
		return nil, err
	}
	for _, dev := range devices {
		args = append(args, "--dev-bind", dev, dev)
	}
	args = append(args, "/gdac-init", "__inner", c.Script)
	cmd := exec.Command("bwrap", args...)
	cmd.Env = s.variables(c.Reason)
	return cmd, nil
}

// Map a physical UUID to its current device minor. Never bind the full
// machine's GPU set just because a virtual or partial request was made.
func devicesFor(ids []string) ([]string, error) {
	if len(ids) == 0 || !strings.HasPrefix(ids[0], "GPU-") {
		return nil, nil
	}
	info, _ := filepath.Glob("/proc/driver/nvidia/gpus/*/information")
	devices := map[string]string{}
	for _, file := range info {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var id, minor string
		for line := range strings.SplitSeq(string(data), "\n") {
			k, v, _ := strings.Cut(line, ":")
			switch k {
			case "GPU UUID":
				id = strings.TrimSpace(v)
			case "Device Minor":
				minor = strings.TrimSpace(v)
			}
		}
		if _, err := strconv.ParseUint(minor, 10, 32); err == nil && id != "" {
			devices[id] = "/dev/nvidia" + minor
		}
	}
	out := []string{"/dev/nvidiactl"}
	for _, id := range ids {
		if devices[id] == "" {
			return nil, fmt.Errorf("no verified device for %s", id)
		}
		out = append(out, devices[id])
	}
	for _, dev := range []string{"/dev/nvidia-uvm", "/dev/nvidia-uvm-tools", "/dev/nvidia-modeset"} {
		if _, err := os.Stat(dev); err == nil {
			out = append(out, dev)
		}
	}
	return out, nil
}
