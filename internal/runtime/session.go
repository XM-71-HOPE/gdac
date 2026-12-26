package runtime

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	s.Tmp = filepath.Join(s.Work, "tmp")
	for _, dir := range []string{s.Tmp, s.Outputs} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Session{}, err
		}
	}
	if kind == "docker" {
		if err := s.openContainer(); err != nil {
			return Session{}, err
		}
	}
	return s, nil
}

func (s Session) variables(reason string) []string {
	path := "/usr/local/bin:/usr/bin:/bin"
	v := []string{"GDAC_JOB_ID=" + s.Job, "GDAC_ATTEMPT_ID=" + s.Attempt, "GDAC_NODE_ID=" + s.Node,
		"GDAC_JOB_DIR=/job", "GDAC_INPUTS=/job/inputs", "GDAC_OUTPUTS=/job/outputs", "GDAC_TMP=/job/tmp",
		"CUDA_VISIBLE_DEVICES=" + strings.Join(s.GPUs, ","), "TMPDIR=/job/tmp"}
	if reason != "" {
		v = append(v, "GDAC_INTERRUPT_REASON="+reason)
	}
	if s.Runtime == "venv" {
		env := filepath.Join(s.Instance, "venv")
		path = env + "/bin:" + path
		v = append(v, "VIRTUAL_ENV="+env, "UV_PROJECT_ENVIRONMENT="+env)
	}
	if s.Runtime != "docker" {
		v = append(v, "PATH="+path, "HOME=/job/tmp", "LANG=C.UTF-8")
	}
	return v
}

func baseArgs() []string {
	return []string{"--unshare-pid", "--as-pid-1", "--unshare-ipc", "--cap-drop", "ALL",
		"--ro-bind", "/usr", "/usr", "--ro-bind", "/bin", "/bin", "--ro-bind", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64", "--ro-bind", "/etc", "/etc", "--ro-bind", "/sys", "/sys",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/dev/shm",
		"--dir", "/job", "--dir", "/job/inputs", "--chdir", "/job"}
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
		args = append(args, "--bind", env, env)
	}
	devices, _ := filepath.Glob("/dev/nvidia*")
	for _, dev := range devices {
		args = append(args, "--dev-bind", dev, dev)
	}
	args = append(args, "/gdac-init", "__inner", c.Script)
	cmd := exec.Command("bwrap", args...)
	cmd.Env = s.variables(c.Reason)
	return cmd, nil
}
