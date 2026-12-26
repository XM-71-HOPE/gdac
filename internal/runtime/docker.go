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

func (s *Session) openContainer() error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	record := filepath.Join(s.Instance, "container")
	scratch := filepath.Join(s.Instance, "scratch")
	s.Tmp = filepath.Join(scratch, s.Attempt)
	if err := os.MkdirAll(s.Tmp, 0700); err != nil {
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
		args := []string{"create", "--workdir", "/job", "--init", "--entrypoint", "/bin/sh",
			"--gpus", `"device=` + strings.Join(s.GPUs, ",") + `"`}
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
		if err := local.Write(record, s.Container); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if !validContainerID(s.Container) {
		return errors.New("invalid container ID")
	}
	if err := exec.CommandContext(ctx, "docker", "start", s.Container).Run(); err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	return exec.CommandContext(ctx, "docker", "exec", s.Container, "ln", "-sfn", "/job/.scratch/"+s.Attempt, "/job/tmp").Run()
}

func (b Backend) CloseSession(s Session) error {
	if s.Runtime != "docker" {
		return nil
	}
	if !validContainerID(s.Container) {
		return errors.New("invalid container ID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// All supervised commands must already be terminal. Do not force an
	// unresponsive container to stop on a timer.
	return exec.CommandContext(ctx, "docker", "stop", "--timeout", "-1", s.Container).Run()
}
