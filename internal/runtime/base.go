package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"gdac/internal/domain"
	"gdac/internal/local"
	"gdac/internal/packages"
)

// A single daemon owns the runtime directory. Serialize builders and last
// unlink for a key, without holding any lock while a job runs.
var baseLocks [64]sync.Mutex

func lockBase(key string) func() {
	n, _ := strconv.ParseUint(key[:2], 16, 8)
	mu := &baseLocks[n%64]
	mu.Lock()
	return mu.Unlock
}

func interpreter(i Instance) (string, error) {
	python := "/usr/bin/python3"
	if v := i.Env.Config.Python; v != "" {
		if !domain.ValidPythonMinor(v) {
			return "", errors.New("invalid Python version")
		}
		python = "/usr/bin/python" + v
	}
	if _, err := os.Stat(python); err != nil {
		return "", err
	}
	return python, nil
}

func validBase(i Instance) bool {
	return i.Env.Runtime == "venv" && !domain.Enabled(i.Env.Writable) && packages.DigestOK(i.Base)
}

func baseKey(i Instance) (string, error) {
	if i.Env.Runtime != "venv" || len(i.Inputs) != len(i.Digests) {
		return "", errors.New("expected a venv with verified inputs")
	}
	for alias := range i.Inputs {
		if !packages.DigestOK(i.Digests[alias]) {
			return "", errors.New("missing build input identity")
		}
	}
	python, err := interpreter(i)
	if err != nil {
		return "", err
	}
	uv, err := exec.LookPath("uv")
	if err != nil {
		return "", err
	}
	// Only reuse builds on this host with the same installed tools.
	key := []any{"gdac-uv-v1", i.Env, i.Digests}
	if i.Unix != nil {
		key = append(key, "unsandboxed-unix-v1", i.Unix.Read)
	}
	for _, bin := range []string{python, uv} {
		path, err := filepath.EvalSymlinks(bin)
		if err != nil {
			return "", err
		}
		st, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		key = append(key, path, st.Size(), st.ModTime().UnixNano())
	}
	data, err := json.Marshal(key)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func checkReference(dir, base string) error {
	ref, err := os.Lstat(filepath.Join(dir, "base"))
	if err != nil {
		return err
	}
	ready, err := os.Lstat(filepath.Join(base, "ready"))
	if err != nil {
		return err
	}
	if !ready.Mode().IsRegular() || !os.SameFile(ref, ready) {
		return errors.New("shared environment reference changed")
	}
	return nil
}

// uv embeds the install path in its scripts. Build in place and publish
// the ready marker last. Each private instance hard-links that marker.
func (b Backend) attachBase(ctx context.Context, dir string, i Instance) error {
	base := filepath.Join(b.Root, "bases", i.Base)
	ready := filepath.Join(base, "ready")
	var key string
	err := local.Read(ready, &key)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(base), 0700); err != nil {
			return err
		}
		if err := os.Mkdir(base, 0700); err != nil {
			return fmt.Errorf("incomplete environment base: %w", err)
		}
		if err := b.prepareVenv(ctx, base, i); err != nil {
			if i.Unix == nil {
				_ = os.RemoveAll(base)
			}
			return err
		}
		if err := local.Write(ready, i.Base); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if key != i.Base {
		return errors.New("environment base identity mismatch")
	}
	return os.Link(ready, filepath.Join(dir, "base"))
}
func (b Backend) dropUnusedBase(key string) error {
	base := filepath.Join(b.Root, "bases", key)
	ready, err := os.Lstat(filepath.Join(base, "ready"))
	if err != nil {
		return err
	}
	if ready.Mode().IsRegular() && ready.Sys().(*syscall.Stat_t).Nlink == 1 {
		return os.RemoveAll(base)
	}
	return nil
}

// A build can briefly outlive the daemon. Keep this shared lock in the
// sandbox supervisor as well, including the interval before uv starts.
func (b Backend) baseBuildLock(exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(b.Root, "base-build.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("shared environment builder still active, retry after it exits: %w", err)
	}
	return f, nil
}

// RecoverBases runs once under the exclusive daemon lock, before builders
// or collectors start. Never use a missing ready marker as proof of orphanhood:
// a damaged environment may still be pinned by an existing instance.
func (b Backend) RecoverBases() error {
	lock, err := b.baseBuildLock(true)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	instances := filepath.Join(b.Root, "instances")
	entries, err := os.ReadDir(instances)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	held := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(instances, e.Name())
		if strings.HasPrefix(e.Name(), ".base-ref-") || strings.HasPrefix(e.Name(), ".base-gc-") {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			continue
		}
		var i Instance
		if local.Read(filepath.Join(dir, "instance"), &i) == nil && packages.DigestOK(i.Base) {
			held[i.Base] = true
		}
		var key string
		if local.Read(filepath.Join(dir, "base"), &key) == nil && packages.DigestOK(key) {
			held[key] = true
		}
	}
	bases := filepath.Join(b.Root, "bases")
	entries, err = os.ReadDir(bases)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		key := e.Name()
		if !e.IsDir() || !packages.DigestOK(key) || held[key] {
			continue
		}
		dir := filepath.Join(bases, key)
		ready := filepath.Join(dir, "ready")
		if _, err := os.Lstat(ready); errors.Is(err, os.ErrNotExist) {
			// A missing result from an unprivileged builder is not
			// evidence that descendants no longer hold the directory.
			if _, e := os.Lstat(filepath.Join(dir, "unix-building")); !errors.Is(e, os.ErrNotExist) {
				continue
			}
			// An interrupted, never-published build. The builder's private
			// mount must not become another build's output.
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			continue
		}
		var got string
		if local.Read(ready, &got) == nil && got == key {
			if err := b.dropUnusedBase(key); err != nil {
				return err
			}
		}
	}
	return nil
}
