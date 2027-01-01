package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/local"
	"gdac/internal/runcheck"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
)

// T92a. The same local facts feed a Compute heartbeat and a Worker poll.
// No user command, real GPU, Unix account change or network is needed.
func TestBoundInstanceRefreshT92a(t *testing.T) {
	for _, kind := range []string{"native", "venv"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			for _, tool := range []string{"uv", "bwrap"} {
				if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\necho called >> \"$0.calls\"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.Node{}
			cfg.ID, cfg.Virtual = "n", true
			cfg.Hardware = scheduler.Node{RAM: 16 * domain.GiB, GPUs: []domain.GPU{{UUID: "virtual", VRAM: 8 * domain.GiB}}}
			s := newServer(dir, cfg, "boot")
			s.runtimes = runcheck.New(s.executor.Backend)
			j := &control.Job{ID: "job", Started: true, Instance: "env", Intent: control.Run,
				Attempts: []*control.Attempt{{ID: "a", Node: "n", Instance: "env", Main: control.Command{Kind: "start", Phase: control.Exited}, Interrupted: "preempt", Released: true}}}
			j.Spec.Environment.Runtime = kind
			state := &control.State{Jobs: map[string]*control.Job{j.ID: j}}
			path := filepath.Join(dir, "work", "instances", j.Instance)
			if err := os.MkdirAll(filepath.Join(path, "venv", "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			python := filepath.Join(path, "venv", "bin", "python")
			if err := os.WriteFile(python, nil, 0700); err != nil {
				t.Fatal(err)
			}
			inst := runtime.Instance{ID: j.Instance, Job: j.ID, Env: j.Spec.Environment}
			if err := local.Write(filepath.Join(path, "instance"), inst); err != nil {
				t.Fatal(err)
			}
			// Simulate the result on a Unix-only node without changing user.
			s.probes = &runcheck.Snapshot{
				Runtimes: map[string]control.RuntimeStatus{kind: {Status: control.RuntimeAvailable, Backend: "unix"}},
				Bindings: map[string]runtime.Availability{kind: {Preferred: "unix"}},
			}
			s.facts.Runtimes = s.probes.Runtimes
			update := func() { s.updateFacts(t.Context(), state, control.Fleet{"n": s.facts}, nil, nil) }
			for _, worker := range []*api.Client{nil, {}} {
				s.worker = worker
				update()
				if p := s.facts.Prepared[j.ID]; p.Failed || p.Instance != j.Instance || p.Runtime != kind || s.facts.RuntimeProblem(j) != control.InstanceUnavailable {
					t.Fatalf("missing instance barrier: %+v", p)
				}
			}
			last := j.Latest()
			j.Attempts = append(j.Attempts, &control.Attempt{ID: "b", Node: "n", Instance: "env", Main: control.Command{Kind: "resume", Phase: control.Ready}})
			j.Allocation = &scheduler.Allocation{}
			if err := s.verify(j); err == nil || err.Error() != control.InstanceUnavailable {
				t.Fatal("pending attempt escaped", err)
			}
			j.Latest().Main.Phase = control.Granted
			if err := s.verify(j); err != nil {
				t.Fatal("interfered with a grant", err)
			}
			j.Attempts = []*control.Attempt{last}
			old := s.facts.Prepared
			s.runtimes.Refresh(t.Context(), kind)
			s.refreshRuntimes()
			if s.facts.RuntimeProblem(j) != "" || s.facts.Prepared[j.ID].Problem != "" || old[j.ID].Problem != control.InstanceUnavailable {
				t.Fatal("refresh must replace both reports atomically", s.facts)
			}
			for range 3 {
				s.refreshRuntimes()
				update()
			}
			data, err := os.ReadFile(filepath.Join(dir, "bwrap.calls"))
			if err != nil || strings.Count(string(data), "called") != 1 {
				t.Fatal("heartbeat repeated probe", string(data), err)
			}
			if kind == "venv" {
				if err := os.Remove(python); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(filepath.Join(path, "instance")); err != nil {
				t.Fatal(err)
			}
			update()
			if s.facts.RuntimeProblem(j) != "" || s.facts.Prepared[j.ID].Problem != "" {
				t.Fatal("missing instance confused with backend loss")
			}
			if _, err := s.executor.Backend.CheckInstance(j.Instance, j.ID); !os.IsNotExist(err) {
				t.Fatal("missing instance hidden", err)
			}
			a := &control.Attempt{ID: "c", Node: "n", Instance: j.Instance, Main: control.Command{ID: "c-resume", Kind: "resume", Phase: control.Planned}}
			j.Attempts = append(j.Attempts, a)
			if err := s.executor.Step(state); err != nil || j.Result != control.Failed || a.Main.Phase != control.Sealed {
				t.Fatal("missing instance did not fail the resume", err, j)
			}
		})
	}
}

// The first poll after restart can see a previously prepared (but never
// launched) instance. Do not publish it as ready before fresh verification.
func TestBoundColdPreparationT92a(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "bwrap"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := config.Node{}
	cfg.ID, cfg.Virtual = "n", true
	cfg.Hardware = scheduler.Node{RAM: 16 * domain.GiB, GPUs: []domain.GPU{{UUID: "virtual", VRAM: 8 * domain.GiB}}}
	s := newServer(dir, cfg, "boot")
	s.runtimes = runcheck.New(s.executor.Backend)
	s.probes = &runcheck.Snapshot{
		Runtimes: map[string]control.RuntimeStatus{"native": {Status: control.RuntimeAvailable, Backend: "unix"}},
		Bindings: map[string]runtime.Availability{"native": {Preferred: "unix"}},
	}
	s.facts.Runtimes = s.probes.Runtimes
	j := &control.Job{ID: "cold", Intent: control.Run}
	j.Spec.Requires.RAM = domain.GiB
	j.Spec.Requires.GPU.VRAM = domain.GiB
	state := &control.State{Jobs: map[string]*control.Job{j.ID: j}}
	id := instanceKey(j, nil, nil)
	path := filepath.Join(dir, "work", "instances", id)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	inst := runtime.Instance{ID: id, Job: j.ID}
	if err := local.Write(filepath.Join(path, "instance"), inst); err != nil {
		t.Fatal(err)
	}
	update := func(order ...string) { s.updateFacts(t.Context(), state, control.Fleet{"n": s.facts}, order, nil) }
	update(j.ID)
	update()
	if p := s.facts.Prepared[j.ID]; p.Failed || p.Instance != "" || s.facts.RuntimeProblem(j) != control.InstanceUnavailable {
		t.Fatalf("unverified instance lost its temporary barrier: %+v", p)
	}
	s.runtimes.Refresh(t.Context(), "native")
	s.refreshRuntimes()
	if p := s.facts.Prepared[j.ID]; p.Instance != "" || p.Problem != "" {
		t.Fatal("refresh skipped verification", p)
	}
	update(j.ID)
	select {
	case done := <-s.completed:
		s.completed <- done
	case <-time.After(3 * time.Second):
		t.Fatal("no new preparation after refresh")
	}
	update()
	if p := s.facts.Prepared[j.ID]; p.Instance != id || p.Problem != "" || p.Failed {
		t.Fatal("not ready", p)
	}
	// A later capability withdrawal must cover this warm cache too.
	if err := os.Remove(filepath.Join(dir, "bwrap")); err != nil {
		t.Fatal(err)
	}
	s.runtimes.Refresh(t.Context(), "native")
	s.refreshRuntimes()
	update()
	if p := s.facts.Prepared[j.ID]; p.Problem != control.InstanceUnavailable || p.Failed || p.Instance != id || s.preparing[id].Problem != "" {
		t.Fatal("overwrote or ignored cached preparation", p)
	}
}
