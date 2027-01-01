package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/local"
)

// Instance belongs to exactly one job. Only the runtime interprets the
// contents of the on-disk record. Published definitions remain immutable.
type Instance struct {
	Managed map[string]string `json:"-"` // local object aliases, only during preparation
	Unix    *jobIdentity      `json:",omitempty"`
	Base    string            `json:",omitempty"`
	Digests map[string]string `json:",omitempty"`
	ID      string
	Job     string
	Env     domain.Environment
	Inputs  map[string]string
}

func (b Backend) instancePath(id string) (string, error) {
	if !identity.ValidName(id) {
		return "", errors.New("invalid instance ID")
	}
	return filepath.Join(b.Root, "instances", id), nil
}

func (b Backend) CheckInstance(id, job string) (Instance, error) {
	return b.CheckPrepared(id, job, nil)
}

// ErrBackendUnavailable is reversible. In particular, a different backend
// being ready for new jobs never migrates or invalidates an existing one.
var ErrBackendUnavailable = errors.New("original instance backend unavailable")

// CheckPrepared additionally checks the last local probe, if present. Check
// the instance itself first so a missing environment keeps its normal result.
// Execution still performs all live identity checks independently.
func (b Backend) CheckPrepared(id, job string, bindings map[string]Availability) (Instance, error) {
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
	if err := inst.checkSeal(root); err != nil {
		return Instance{}, err
	}
	if inst.Base != "" || !domain.Enabled(inst.Env.Writable) {
		if !validBase(inst) {
			return Instance{}, errors.New("invalid shared environment")
		}
		base := filepath.Join(b.Root, "bases", inst.Base)
		if err := checkReference(root, base); err != nil {
			return Instance{}, err
		}
		root = base
	}
	if inst.Env.Runtime == "venv" {
		if _, err := os.Stat(filepath.Join(root, "venv", "bin", "python")); err != nil {
			return inst, err
		}
	}
	name := inst.Env.Runtime
	if name == "" {
		name = "native"
	}
	if bindings != nil && !bindings[name].Supports(inst) {
		return inst, ErrBackendUnavailable
	}
	if inst.Unix != nil {
		if err := b.checkLease(inst.Job, inst.Unix); err != nil {
			return Instance{}, err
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
	if i.Base != "" {
		return errors.New("instance base must be selected by runtime")
	}
	if i.Unix != nil {
		return errors.New("runtime identity supplied by caller")
	}
	if i.Env.Runtime == "" || i.Env.Runtime == "native" || i.Env.Runtime == "venv" {
		if err := b.chooseIsolation(ctx, &i, dir); err != nil {
			return err
		}
	}
	i.Managed = nil
	if !domain.Enabled(i.Env.Writable) {
		i.Base, err = baseKey(i)
		if err != nil {
			return err
		}
		unlock := lockBase(i.Base)
		defer unlock()
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if i.Base != "" {
		// Only the venv needs a fixed build path. Publish the per-job
		// reference and its metadata together, never a half-created instance.
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			tmp, err := os.MkdirTemp(filepath.Dir(dir), ".base-ref-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp)
			if err := b.attachBase(ctx, tmp, i); err != nil {
				return err
			}
			if err := i.save(tmp); err != nil {
				return err
			}
			if err := os.Rename(tmp, dir); err != nil {
				return err
			}
			return local.SyncDir(filepath.Dir(dir))
		} else if err != nil {
			return err
		}
		return b.matchInstance(i)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		return b.matchInstance(i)
	}
	switch i.Env.Runtime {
	case "", "native":
		if i.Unix == nil {
			if _, err := exec.LookPath("bwrap"); err != nil {
				return err
			}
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
	return i.save(dir)
}

func (b Backend) matchInstance(i Instance) error {
	prev, err := b.CheckInstance(i.ID, i.Job)
	if err != nil {
		return fmt.Errorf("incomplete instance, refusing to overwrite: %w", err)
	}
	if !reflect.DeepEqual(prev, i) {
		return errors.New("instance configuration changed")
	}
	return nil
}

func (b Backend) prepareVenv(ctx context.Context, dir string, i Instance) error {
	if i.Unix != nil {
		return b.preparePrivate(ctx, dir, i)
	}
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
	var lock *os.File
	if i.Base != "" {
		lock, err = b.baseBuildLock(false)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	run := func(args ...string) error {
		bw := append(baseArgs(), "--die-with-parent", "--bind", env, env, "--bind", cache, "/cache", "--ro-bind", uv, "/gdac-uv")
		for alias, path := range i.Inputs {
			if !identity.ValidName(alias) || !filepath.IsAbs(path) {
				return errors.New("invalid project mapping")
			}
			bw = append(bw, "--ro-bind", path, "/job/inputs/"+alias)
		}
		if lock != nil {
			// Keep bwrap's PID 1 monitor alive to hold the inherited file
			// description. The build itself must not receive the descriptor.
			bw = slices.DeleteFunc(bw, func(arg string) bool { return arg == "--as-pid-1" })
			bw = append(bw, "--sync-fd", "3")
		}
		cmd := exec.CommandContext(ctx, "bwrap", append(append(bw, "/gdac-uv"), args...)...)
		if lock != nil {
			cmd.ExtraFiles = []*os.File{lock}
		}
		cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "UV_CACHE_DIR=/cache", "UV_LINK_MODE=copy", "UV_PYTHON_DOWNLOADS=never", "UV_PROJECT_ENVIRONMENT=" + env}
		if os.Getenv("UV_OFFLINE") == "1" {
			cmd.Env = append(cmd.Env, "UV_OFFLINE=1")
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("uv %s: %w: %.1024s", args[0], err, out)
		}
		return nil
	}
	python, err := interpreter(i)
	if err != nil {
		return err
	}
	if err := run("venv", "--python", python, env); err != nil {
		return err
	}
	conf := i.Env.Config
	if conf.Project != "" {
		if _, ok := i.Inputs[conf.Project]; !ok {
			return errors.New("venv project input not found")
		}
		return run("sync", "--locked", "--python", python, "--project", "/job/inputs/"+conf.Project)
	}
	if len(conf.Dependencies) > 0 {
		return run(append([]string{"pip", "install", "--python", env + "/bin/python", "--"}, conf.Dependencies...)...)
	}
	return nil
}

// DestroyInstance is called only after the control plane has withdrawn all
// rights to use the instance. Outputs and package paths are outside this tree.
func (b Backend) DestroyInstance(id, job string) error {
	i, err := b.CheckInstance(id, job)
	if err != nil {
		return err
	}
	dir, _ := b.instancePath(id)
	var container string
	err = local.Read(filepath.Join(dir, "container"), &container)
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
	if i.Base == "" {
		return os.RemoveAll(dir)
	}
	unlock := lockBase(i.Base)
	defer unlock()
	if _, err := b.CheckInstance(id, job); err != nil {
		return err
	}
	// Detach atomically after the second identity check. Startup can
	// finish an interrupted deletion without revisiting any live instance.
	retired := filepath.Join(filepath.Dir(dir), ".base-gc-"+id)
	if err := os.Rename(dir, retired); err != nil {
		return err
	}
	if err := os.RemoveAll(retired); err != nil {
		return err
	}
	return b.dropUnusedBase(i.Base)
}
