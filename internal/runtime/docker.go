package runtime

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gdac/internal/local"
)

func validContainerID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

// Container bindings survive session close. A preserved writable layer must
// not silently resume with a different GPU allocation or obsolete input path.
type containerBinding struct {
	GPUs    []string
	Inputs  map[string]string
	Attempt string
}

func containerStopped(id string) bool {
	if !validContainerID(id) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.State.Status}}", id).Output()
	return err == nil && strings.TrimSpace(string(state)) == "exited"
}

func (s *Session) openContainer() error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	record := filepath.Join(s.Instance, "container")
	binding := filepath.Join(s.Instance, "bindings")
	expected := containerBinding{s.GPUs, s.Inputs, s.Attempt}
	scratch := filepath.Join(s.Instance, "scratch")
	s.Tmp = filepath.Join(scratch, s.Attempt)
	if err := os.MkdirAll(scratch, 0700); err != nil {
		return err
	}
	err := local.Read(record, &s.Container)
	if errors.Is(err, os.ErrNotExist) {
		var image string
		if err := local.Read(filepath.Join(s.Instance, "image"), &image); err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args := []string{"create", "--workdir", "/job", "--init", "--entrypoint", "/bin/sh"}
		if len(s.GPUs) > 0 && strings.HasPrefix(s.GPUs[0], "GPU-") {
			args = append(args, "--gpus", `"device=`+strings.Join(s.GPUs, ",")+`"`)
		} else if len(s.GPUs) == 0 {
			// Override image defaults even on hosts using the NVIDIA runtime.
			args = append(args, "--env", "NVIDIA_VISIBLE_DEVICES=void")
		}
		bind := func(src, dst string, ro bool) error {
			if !filepath.IsAbs(src) || strings.ContainsAny(src, ",\n\r\"") {
				return fmt.Errorf("unsupported mount %q", src)
			}
			m := "type=bind,src=" + src + ",dst=" + dst
			if ro {
				m += ",readonly"
			}
			args = append(args, "--mount", m)
			return nil
		}
		if err := bind(exe, "/gdac-init", true); err != nil {
			return err
		}
		if err := bind(s.Outputs, "/job/outputs", false); err != nil {
			return err
		}
		if err := bind(scratch, "/job/.scratch", false); err != nil {
			return err
		}
		for _, alias := range slices.Sorted(maps.Keys(s.Inputs)) {
			if err := bind(s.Inputs[alias], "/job/inputs/"+alias, true); err != nil {
				return err
			}
		}
		out, err := exec.CommandContext(ctx, "docker", append(args, image, "-c", "exec sleep infinity")...).Output()
		if err != nil {
			return fmt.Errorf("create container: %w", err)
		}
		s.Container = strings.TrimSpace(string(out))
		if !validContainerID(s.Container) {
			return errors.New("invalid container ID")
		}
		if err := local.Write(binding, expected); err != nil {
			return err
		}
		if err := local.Write(record, s.Container); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if !validContainerID(s.Container) {
		return errors.New("invalid container ID")
	}
	var prev containerBinding
	if err := local.Read(binding, &prev); err != nil {
		return err
	}
	if !slices.Equal(prev.GPUs, s.GPUs) || !maps.Equal(prev.Inputs, s.Inputs) {
		return errors.New("preserved container GPU or input bindings differ from this assignment")
	}
	if prev.Attempt != s.Attempt {
		if !containerStopped(s.Container) {
			return errors.New("prior container session not confirmed stopped")
		}
		if err := local.Write(binding, expected); err != nil {
			return err
		}
	}
	// The parent is a persistent bind mount. Never adopt a directory
	// planted by an earlier attempt in the same container.
	if err := s.createScratch(); err != nil {
		return err
	}
	if err := exec.CommandContext(ctx, "docker", "start", s.Container).Run(); err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	if err := exec.CommandContext(ctx, "docker", "exec", s.Container, "ln", "-sfn", "/job/.scratch/"+s.Attempt, "/job/tmp").Run(); err != nil {
		return errors.Join(err, (Backend{}).CloseSession(*s))
	}
	return nil
}

func (b Backend) CloseSession(s Session) error {
	if s.Unix != nil {
		if err := b.checkBinding(s); err != nil {
			return err
		}
		if err := local.Write(filepath.Join(s.Work, ".control", "closed"), true); err != nil {
			return err
		}
		return b.CheckDedicatedGPU(s)
	}
	if s.Runtime != "docker" {
		return nil
	}
	if !validContainerID(s.Container) {
		return errors.New("invalid container ID")
	}
	var prev containerBinding
	if err := local.Read(filepath.Join(s.Instance, "bindings"), &prev); err != nil {
		return err
	}
	if prev.Attempt != s.Attempt {
		return errors.New("refusing to close another attempt")
	}
	if containerStopped(s.Container) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// All supervised commands must already be terminal. Do not force an
	// unresponsive container to stop on a timer.
	return exec.CommandContext(ctx, "docker", "stop", "--timeout", "-1", s.Container).Run()
}
