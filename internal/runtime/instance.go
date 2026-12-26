package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/local"
)

// Instance belongs to exactly one job. Only the runtime interprets the
// contents of the on-disk record. Published definitions remain immutable.
type Instance struct {
	ID     string
	Job    string
	Env    domain.Environment
	Inputs map[string]string
}

func (b Backend) instancePath(id string) (string, error) {
	if !identity.ValidName(id) {
		return "", errors.New("invalid instance ID")
	}
	return filepath.Join(b.Root, "instances", id), nil
}

func (b Backend) CheckInstance(id, job string) (Instance, error) {
	var inst Instance
	root, err := b.instancePath(id)
	if err != nil {
		return inst, err
	}
	if err := local.Read(filepath.Join(root, "instance"), &inst); err != nil {
		return inst, err
	}
	if inst.ID != id || inst.Job != job {
		return Instance{}, errors.New("instance identity mismatch")
	}
	if inst.Env.Runtime == "venv" {
		if _, err := os.Stat(filepath.Join(root, "venv", "bin", "python")); err != nil {
			return inst, err
		}
	}
	return inst, nil
}

func (b Backend) PrepareInstance(ctx context.Context, i Instance) error {
	dir, err := b.instancePath(i.ID)
	if err != nil {
		return err
	}
	if !identity.ValidName(i.Job) || i.Env.Package != "" {
		return errors.New("unresolved environment or job")
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		prev, err := b.CheckInstance(i.ID, i.Job)
		if err != nil {
			return fmt.Errorf("incomplete instance, refusing to overwrite: %w", err)
		}
		if !reflect.DeepEqual(prev, i) {
			return errors.New("instance configuration changed")
		}
		return nil
	}
	switch i.Env.Runtime {
	case "", "native":
		if _, err := exec.LookPath("bwrap"); err != nil {
			return err
		}
	case "venv":
		if err := b.prepareVenv(ctx, dir, i); err != nil {
			return err
		}
	case "docker":
		image := i.Env.Config.Image
		if image == "" || strings.HasPrefix(image, "-") {
			return errors.New("invalid image")
		}
		if err := exec.CommandContext(ctx, "docker", "image", "inspect", image).Run(); err != nil {
			if err := exec.CommandContext(ctx, "docker", "pull", image).Run(); err != nil {
				return err
			}
		}
		if err := local.Write(filepath.Join(dir, "image"), image); err != nil {
			return err
		}
	default:
		return errors.New("unsupported runtime")
	}
	return local.Write(filepath.Join(dir, "instance"), i)
}

func (b Backend) prepareVenv(ctx context.Context, dir string, i Instance) error {
	uv, err := exec.LookPath("uv")
	if err != nil {
		return err
	}
	env := filepath.Join(dir, "venv")
	cache := filepath.Join(b.Root, "uv-cache")
	for _, d := range []string{env, cache} {
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
	}
	run := func(args ...string) error {
		bw := append(baseArgs(), "--bind", env, env, "--bind", cache, "/cache", "--ro-bind", uv, "/gdac-uv")
		for alias, path := range i.Inputs {
			if !identity.ValidName(alias) || !filepath.IsAbs(path) {
				return errors.New("invalid project mapping")
			}
			bw = append(bw, "--ro-bind", path, "/job/inputs/"+alias)
		}
		cmd := exec.CommandContext(ctx, "bwrap", append(append(bw, "/gdac-uv"), args...)...)
		cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "UV_CACHE_DIR=/cache", "UV_LINK_MODE=copy", "UV_PYTHON_DOWNLOADS=never", "UV_PROJECT_ENVIRONMENT=" + env}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("uv %s: %w: %.1024s", args[0], err, out)
		}
		return nil
	}
	if err := run("venv", "--python", "/usr/bin/python3", env); err != nil {
		return err
	}
	conf := i.Env.Config
	if conf.Project != "" {
		if _, ok := i.Inputs[conf.Project]; !ok {
			return errors.New("venv project input not found")
		}
		return run("sync", "--locked", "--project", "/job/inputs/"+conf.Project)
	}
	if len(conf.Dependencies) > 0 {
		return run(append([]string{"pip", "install", "--python", env + "/bin/python", "--"}, conf.Dependencies...)...)
	}
	return nil
}

// DestroyInstance is called only after the control plane has withdrawn all
// rights to use the instance. Outputs and package paths are outside this tree.
func (b Backend) DestroyInstance(id, job string) error {
	if _, err := b.CheckInstance(id, job); err != nil {
		return err
	}
	dir, _ := b.instancePath(id)
	var container string
	err := local.Read(filepath.Join(dir, "container"), &container)
	if err == nil {
		if !validContainerID(container) {
			return errors.New("invalid container identity")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "docker", "rm", container).Run(); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(dir)
}
