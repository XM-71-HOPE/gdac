package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/executor"
	"gdac/internal/local"
	"gdac/internal/packages"
	"gdac/internal/resources"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
	"github.com/pelletier/go-toml/v2"
)

type prepared struct {
	id     string
	result control.Preparation
}

func (s *server) hardware(ctx context.Context) scheduler.Node {
	n := s.cfg.Hardware
	n.ID = s.cfg.ID
	if !s.cfg.Virtual {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var err error
		n, err = resources.Discover(ctx, n)
		if err != nil {
			n.Unavailable = err.Error()
		}
	}
	return n
}

func (s *server) verify(j *control.Job) error {
	// Wait for the voter to withdraw a pending start. An existing grant,
	// running command or release is independent of current probe results.
	if j.Latest().Main.Pending() {
		if why := s.facts.RuntimeProblem(j); why != "" {
			return errors.New(why)
		}
	}
	n := s.hardware(context.Background())
	if n.Unavailable != "" {
		return errors.New(n.Unavailable)
	}
	if j.Latest().Main.Done() {
		return nil
	}
	if j.Allocation == nil || j.Allocation.RAM > n.RAM-n.External.RAM {
		return errors.New("insufficient host RAM")
	}
	for uuid, need := range j.Allocation.VRAM {
		i := slices.IndexFunc(n.GPUs, func(g domain.GPU) bool { return g.UUID == uuid })
		if i < 0 || n.GPUs[i].VRAM-n.External.VRAM[uuid] < need {
			return errors.New("GPU unavailable")
		}
	}
	return nil
}

func (s *server) resolved(c control.Catalog, inputs map[string]control.Input) (map[string]string, error) {
	var paths map[string]string
	for alias, i := range inputs {
		if !c.Available(i.Ref(), s.cfg.ID) {
			return nil, fmt.Errorf("missing local input %s", i.Ref())
		}
		v := c.Versions[i.Ref()]
		if v.Input != i {
			return nil, errors.New("locked version mismatch")
		}
		path, err := s.replicaPath(v)
		if err != nil {
			return nil, err
		}
		if paths == nil {
			paths = map[string]string{}
		}
		paths[alias] = path
	}
	return paths, nil
}

// Build a verifier over a private snapshot before starting background I/O.
// Never invalidate a replica replaced concurrently with our scan.
func (s *server) verifier(inputs map[string]control.Input, paths map[string]string) func() error {
	node := s.cfg.ID
	copies := map[string]control.Replica{}
	for alias, i := range inputs {
		copies[alias] = s.catalog.Versions[i.Ref()].Replicas[node]
	}
	return func() error {
		for alias, path := range paths {
			i := inputs[alias]
			integrity, err := packages.Check(path, i.Digest)
			if err == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			bad := invalidReplica{Integrity: integrity, Input: i, Previous: copies[alias], Reason: err.Error()}
			if s.worker != nil {
				_ = s.worker.Call(ctx, "", "/v1/worker/invalid", bad, new(bool))
			} else {
				_ = s.record(ctx, func(st *control.State, f control.Fleet) error {
					markInvalid(st, node, bad)
					return nil
				})
			}
			return errors.New(control.InputUnavailable)
		}
		return nil
	}
}

func (s *server) paths(j *control.Job) (map[string]string, error) {
	p, err := s.resolved(s.catalog, j.Inputs)
	if err != nil {
		return nil, errors.New(control.InputUnavailable)
	}
	if len(p) == 0 {
		return p, nil
	}
	check := s.checks[j.Latest().ID]
	if check == nil {
		check = make(chan error, 1)
		s.checks[j.Latest().ID] = check
		verify := s.verifier(maps.Clone(j.Inputs), p)
		go func() { check <- verify() }()
	}
	select {
	case err := <-check:
		check <- err
		// A cached digest is not authority to follow a replacement symlink.
		// Leave first-pass integrity failures to verifier so it can report
		// missing inputs and permit ordinary transfer repair.
		if err == nil {
			for alias, path := range p {
				v := s.catalog.Versions[j.Inputs[alias].Ref()]
				if v.Replicas[s.cfg.ID].Origin == "link" && config.CheckRootDir(path) != nil {
					return nil, errors.New(control.InputUnavailable)
				}
			}
		}
		return p, err
	default:
		return nil, executor.ErrChecking
	}
}

func definition(path string, input control.Input) (domain.Environment, string, error) {
	var def struct {
		Name     string
		Version  string
		Type     string
		Runtime  string
		Writable *bool
		Config   domain.EnvironmentConfig
		Requires struct {
			Node struct {
				OS     string
				Arch   string
				Vendor string `toml:"gpu_vendor"`
			}
		}
	}
	data, err := packages.ReadSmall(path, "gdac.toml", 1<<20)
	if err != nil {
		return domain.Environment{}, "", err
	}
	if err := toml.Unmarshal(data, &def); err != nil {
		return domain.Environment{}, "", err
	}
	if def.Name != input.Name || def.Version != input.Version || def.Type != "environment" {
		return domain.Environment{}, "", errors.New("environment metadata mismatch")
	}
	host := def.Requires.Node
	if host.OS != "" && host.OS != goruntime.GOOS || host.Arch != "" && host.Arch != goruntime.GOARCH && !(host.Arch == "x86_64" && goruntime.GOARCH == "amd64") {
		return domain.Environment{}, "", errors.New("environment host requirements do not match")
	}
	env := domain.Environment{Runtime: def.Runtime, Config: def.Config, Writable: def.Writable}
	if env.Runtime == "venv" && env.Config.Project == "" && len(env.Config.Dependencies) == 0 {
		if _, err := os.Stat(filepath.Join(path, "uv.lock")); err == nil {
			env.Config.Project = "gdac-environment"
		}
	}
	return env, host.Vendor, nil
}

func runtimeName(env domain.Environment) string {
	if env.Runtime == "" {
		return "native"
	}
	return env.Runtime
}

func instanceKey(j *control.Job, inputs map[string]control.Input, paths map[string]string) string {
	data, _ := json.Marshal([]any{inputs, paths})
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%s-g%d-%x", j.ID, j.Generation, sum[:12])
}

// Publish the inventory and per-instance verdicts together, including the
// Worker poll that precedes its next updateFacts. Never mutate a cached build.
func (s *server) refreshRuntimes() {
	next := s.runtimes.Current()
	if next == nil || next == s.probes {
		return
	}
	s.probes, s.facts.Runtimes = next, next.Runtimes
	s.facts.Prepared = maps.Clone(s.facts.Prepared)
	// Cold-cache observations are not completed builds. Re-enter normal
	// preparation (and input verification) after the next probe.
	cold := func(_ string, p control.Preparation) bool {
		return p.Instance == "" && p.Problem == control.InstanceUnavailable
	}
	maps.DeleteFunc(s.preparing, cold)
	maps.DeleteFunc(s.facts.Prepared, cold)
	for id, p := range s.facts.Prepared {
		if p.Instance != "" {
			s.facts.Prepared[id] = s.instanceReport(id, p)
		}
	}
}

func (s *server) instanceReport(job string, p control.Preparation) control.Preparation {
	var bindings map[string]runtime.Availability
	if s.probes != nil {
		bindings = s.probes.Bindings
	}
	inst, err := s.executor.Backend.CheckPrepared(p.Instance, job, bindings)
	p.Problem = ""
	switch {
	case err == nil:
		p.Runtime = runtimeName(inst.Env)
	case errors.Is(err, runtime.ErrBackendUnavailable):
		p.Runtime, p.Problem = runtimeName(inst.Env), control.InstanceUnavailable
	case !errors.Is(err, os.ErrNotExist):
		p.Problem = err.Error()
	}
	// A missing instance is still handled by the normal execution failure
	// path. In particular it is not a reason to wait for another refresh.
	return p
}

func (s *server) updateFacts(ctx context.Context, st *control.State, fleet control.Fleet, order []string, workerSets map[string]*scheduler.GPUSet) {
	s.catalog = st.Catalog
	for len(s.completed) > 0 {
		done := <-s.completed
		if done.result.Problem == control.InputUnavailable {
			delete(s.preparing, done.id)
		} else {
			s.preparing[done.id] = done.result
		}
	}
	if time.Now().UnixMilli()-s.facts.SampledAt >= 2000 {
		s.facts.Hardware = s.hardware(ctx)
		if !s.cfg.Virtual && s.facts.Hardware.Unavailable == "" {
			roots := map[int]string{}
			incomplete := map[string]bool{}
			for _, j := range st.Jobs {
				a := j.Latest()
				if a == nil || a.Node != s.cfg.ID || a.Settled() {
					continue
				}
				for _, cmd := range a.Commands() {
					if cmd.Done() || cmd.Pending() {
						continue
					}
					v, err := s.executor.Backend.InspectCommand(cmd.ID)
					if err == nil && v.Started && !v.Done && !v.Unknown && v.WatcherPID > 0 && v.Attempt == a.ID {
						roots[v.WatcherPID] = a.ID
						// A Docker client is a watcher descendant. The engine's
						// container processes need not be.
						if a.Runtime == "docker" || j.Spec.Environment.Runtime == "docker" {
							incomplete[a.ID] = true
						}
					} else if cmd.Phase == control.Running || err != nil || v.Unknown {
						// A readable hook alone cannot stand in for the main.
						incomplete[a.ID] = true
					}
				}
			}
			query, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			s.facts.Hardware.Measured = resources.Attribute(query, roots, incomplete)
			cancel()
		}
		s.facts.Progress = map[string]string{}
		for _, j := range st.Jobs {
			a := j.Latest()
			if a == nil || a.Node != s.cfg.ID || a.Released || !a.Main.Begun() {
				continue
			}
			var sess runtime.Session
			if local.Read(filepath.Join(s.executor.Backend.Root, "sessions", a.ID, "session"), &sess) != nil || sess.Attempt != a.ID {
				continue
			}
			if data, err := packages.ReadSmall(sess.Tmp, "progress", 256); err == nil && utf8.Valid(data) {
				s.facts.Progress[a.ID] = strings.Join(strings.Fields(string(data)), " ")
			}
		}
		s.facts.SampledAt = time.Now().UnixMilli()
	}
	for id := range s.checks {
		active := false
		for _, j := range st.Jobs {
			if a := j.Latest(); a != nil && a.ID == id && !a.Main.Begun() && !a.Main.Done() {
				active = true
				break
			}
		}
		if !active {
			delete(s.checks, id)
		}
	}
	out := map[string]control.Preparation{}
	hardware := s.facts.Hardware
	facts := fleet[s.cfg.ID]
	if facts.Policy != nil && facts.Policy.AutomaticGC() && time.Now().After(s.nextGC) {
		s.nextGC = time.Now().Add(time.Minute)
		go s.automaticCleanup(ctx)
	}
	hardware.Labels = facts.Hardware.Labels
	hardware.MaxCPUOnlyJobs = facts.Hardware.MaxCPUOnlyJobs
	remaining := facts.Policy.Parallel()
	for _, p := range s.preparing {
		if p.Problem == control.Preparing {
			remaining--
		}
	}
	// Refresh all previously built instances. Only new builds consume a slot.
	rank := map[string]int{}
	for i, id := range order {
		rank[id] = i + 1
	}
	ids := slices.Sorted(maps.Keys(st.Jobs))
	slices.SortStableFunc(ids, func(a, b string) int { return rank[a] - rank[b] })
	for _, id := range ids {
		j := st.Jobs[id]
		if j.Result != "" || j.Intent == control.Pause || j.Spec.Requires.Node.ID != "" && j.Spec.Requires.Node.ID != s.cfg.ID {
			continue
		}
		set := workerSets[id]
		if s.worker == nil {
			var err error
			set, err = st.GPUSet(j)
			if err != nil {
				continue
			}
		}
		if !j.Started && (j.Rejected[s.cfg.ID] != "" || st.WaitingFor(j, fleet.Live) != "" || hardware.Unavailable != "" || hardware.MatchesPlacement(j.Spec.Requires.Requirements, set) != nil) {
			continue
		}
		if (j.Started || j.Allocation != nil) && j.Latest().Node != s.cfg.ID {
			continue
		}
		inputs, _, err := st.Catalog.Resolve(j, s.cfg.ID, false, nil)
		if err != nil {
			out[id] = control.Preparation{Generation: j.Generation, Problem: err.Error()}
			continue
		}
		if j.Started || j.Allocation != nil {
			p := control.Preparation{Generation: j.Generation, Instance: j.Instance, Inputs: j.Inputs}
			out[id] = s.instanceReport(id, p)
			continue
		}
		paths, err := s.resolved(st.Catalog, inputs)
		if err != nil {
			out[id] = control.Preparation{Generation: j.Generation, Problem: err.Error()}
			continue
		}
		instance := instanceKey(j, inputs, paths)
		if p, ok := s.preparing[instance]; ok {
			// A package can reveal a missing runtime only after resolution. A new
			// positive probe unblocks that preparation without a manual job retry.
			switch {
			case p.Instance != "" && s.probes != nil:
				if prev := s.facts.Prepared[id]; prev.Instance == p.Instance {
					p.Problem = prev.Problem
				} else {
					p = s.instanceReport(id, p)
				}
				out[id] = p
				continue
			case p.Instance == "" && p.Runtime != "" && !p.Failed &&
				p.Problem != control.InstanceUnavailable && s.facts.RuntimeIssue(p.Runtime) == "":
				delete(s.preparing, instance)
			default:
				out[id] = p
				continue
			}
		}
		if j.Spec.Environment.Package == "" && s.facts.RuntimeProblem(j) != "" {
			continue
		}
		if rank[id] == 0 || remaining <= 0 {
			continue
		}
		// After a daemon restart the preparation cache is empty but an
		// instance may already exist on disk. Wait for its original backend
		// before attempting to reuse it, without recording a failed build.
		if s.probes != nil {
			p := s.instanceReport(id, control.Preparation{Generation: j.Generation, Instance: instance, Inputs: inputs})
			if p.Problem == control.InstanceUnavailable {
				// No fresh verification yet. A refresh cannot promote this
				// observation into a completed preparation.
				p.Instance = ""
				s.preparing[instance] = p
				out[id] = p
				continue
			}
		}
		remaining--
		verify := s.verifier(inputs, paths)
		s.preparing[instance] = control.Preparation{Generation: j.Generation, Problem: control.Preparing}
		out[id] = s.preparing[instance]
		i := runtime.Instance{ID: instance, Job: id, Env: j.Spec.Environment, Inputs: paths}
		// Supply only node-local storage facts. An external link (even one
		// that names a similar path) never grants permission to modify a file.
		for alias, input := range inputs {
			if r, ok := st.Catalog.Versions[input.Ref()].Replicas[s.cfg.ID]; ok && !r.Reference() {
				if i.Managed == nil {
					i.Managed = make(map[string]string)
				}
				i.Managed[alias] = input.Digest
			}
		}
		generation := j.Generation
		available := control.Facts{Runtimes: s.facts.Runtimes}
		go func(spec domain.Spec) {
			p := control.Preparation{Instance: instance, Inputs: inputs}
			problem := verify()
			if problem == nil && i.Env.Package != "" {
				i.Env, p.Vendor, problem = definition(paths["gdac-environment"], inputs["gdac-environment"])
				if problem == nil && spec.Environment.Writable != nil {
					if !domain.Enabled(i.Env.Writable) && *spec.Environment.Writable {
						problem = errors.New("environment requires read-only use")
					} else {
						i.Env.Writable = spec.Environment.Writable
					}
				}
				if problem == nil {
					spec.Environment = i.Env
					problem = spec.ValidateEnvironment(true)
					if problem == nil && p.Vendor != "" {
						var merged domain.Requirements
						merged, problem = scheduler.WithVendor(spec.Requires.Requirements, p.Vendor)
						if problem == nil {
							problem = hardware.MatchesPlacement(merged, set)
						}
					}
				}
			}
			if problem == nil {
				p.Runtime = runtimeName(i.Env)
				if reason := available.RuntimeIssue(p.Runtime); reason != "" {
					p.Instance, p.Problem, p.Generation = "", reason, generation
					select {
					case s.completed <- prepared{instance, p}:
					case <-ctx.Done():
					}
					return
				}
				if !domain.Enabled(i.Env.Writable) {
					i.Digests = map[string]string{}
					for alias, input := range inputs {
						i.Digests[alias] = input.Digest
					}
					if len(inputs) == 0 {
						i.Digests = nil
					}
				}
				problem = s.executor.Prepare(ctx, i)
			}
			if problem != nil {
				p = control.Preparation{Failed: true, Problem: problem.Error()}
			}
			p.Generation = generation
			select {
			case s.completed <- prepared{instance, p}:
			case <-ctx.Done():
			}
		}(j.Spec)
	}
	s.facts.Prepared = out
}
