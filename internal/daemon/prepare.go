package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"gdac/internal/executor"
	"gdac/internal/packages"
	"github.com/pelletier/go-toml/v2"
	"maps"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"time"

	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/resources"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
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

func (s *server) paths(j *control.Job) (map[string]string, error) {
	p, err := s.resolved(s.catalog, j.Inputs)
	if err != nil || len(p) == 0 {
		return p, err
	}
	check := s.checks[j.Latest().ID]
	if check == nil {
		check = make(chan error, 1)
		s.checks[j.Latest().ID] = check
		inputs := maps.Clone(j.Inputs)
		go func() {
			for alias, path := range p {
				if err := packages.Verify(path, inputs[alias].Digest); err != nil {
					check <- err
					return
				}
			}
			check <- nil
		}()
	}
	select {
	case err := <-check:
		check <- err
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
		Config   domain.EnvironmentConfig
		Requires struct {
			Node struct {
				OS     string
				Arch   string
				Vendor string `toml:"gpu_vendor"`
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(path, "gdac.toml"))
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
	env := domain.Environment{Runtime: def.Runtime, Config: def.Config}
	if env.Runtime == "venv" && env.Config.Project == "" && len(env.Config.Dependencies) == 0 {
		if _, err := os.Stat(filepath.Join(path, "uv.lock")); err == nil {
			env.Config.Project = "gdac-environment"
		}
	}
	return env, host.Vendor, nil
}

func (s *server) updateFacts(ctx context.Context, st *control.State) {
	s.catalog = st.Catalog
	for len(s.completed) > 0 {
		done := <-s.completed
		s.preparing[done.id] = done.result
	}
	if time.Now().UnixMilli()-s.facts.SampledAt >= 2000 {
		s.facts.Hardware = s.hardware(ctx)
		if !s.cfg.Virtual && s.facts.Hardware.Unavailable == "" {
			roots := map[int]string{}
			for _, j := range st.Jobs {
				a := j.Latest()
				if a == nil || a.Node != s.cfg.ID || a.Released {
					continue
				}
				for _, cmd := range a.Commands() {
					if cmd.Done() || cmd.Pending() {
						continue
					}
					v, err := s.executor.Backend.InspectCommand(cmd.ID)
					if err == nil && v.Started && !v.Done && !v.Unknown && v.WatcherPID > 0 && v.Attempt == a.ID {
						roots[v.WatcherPID] = a.ID
					}
				}
			}
			query, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			s.facts.Hardware.Measured = resources.Attribute(query, roots)
			cancel()
		}
		s.facts.SampledAt = time.Now().UnixMilli()
	}
	out := map[string]control.Preparation{}
	for _, id := range slices.Sorted(maps.Keys(st.Jobs)) {
		j := st.Jobs[id]
		if j.Result != "" || j.Intent == control.Pause || j.Spec.Requires.Node.ID != "" && j.Spec.Requires.Node.ID != s.cfg.ID {
			continue
		}
		if j.Started && j.Latest().Node != s.cfg.ID {
			continue
		}
		inputs, _, err := st.Catalog.Resolve(j, s.cfg.ID, false, nil)
		if err != nil {
			out[id] = control.Preparation{Problem: err.Error()}
			continue
		}
		if j.Started {
			p := control.Preparation{Instance: j.Instance, Inputs: j.Inputs}
			if _, err := s.executor.Backend.CheckInstance(j.Instance, j.ID); err != nil && !errors.Is(err, os.ErrNotExist) {
				p.Problem = err.Error()
			}
			out[id] = p
			continue
		}
		data, _ := json.Marshal(inputs)
		sum := sha256.Sum256(data)
		instance := fmt.Sprintf("%s-g%d-%x", id, j.Generation, sum[:12])
		if p, ok := s.preparing[instance]; ok {
			out[id] = p
			continue
		}
		paths, err := s.resolved(st.Catalog, inputs)
		if err != nil {
			out[id] = control.Preparation{Problem: err.Error()}
			continue
		}
		s.preparing[instance] = control.Preparation{Problem: "preparing environment"}
		out[id] = s.preparing[instance]
		i := runtime.Instance{ID: instance, Job: id, Env: j.Spec.Environment, Inputs: paths}
		generation := j.Generation
		go func(spec domain.Spec) {
			p := control.Preparation{Instance: instance, Inputs: inputs}
			var problem error
			for alias, path := range paths {
				if problem = packages.Verify(path, inputs[alias].Digest); problem != nil {
					break
				}
			}
			if problem == nil && i.Env.Package != "" {
				i.Env, p.Vendor, problem = definition(paths["gdac-environment"], inputs["gdac-environment"])
				if problem == nil && i.Env.Config.Project != "gdac-environment" {
					spec.Environment = i.Env
					problem = spec.Validate()
				}
			}
			if problem == nil {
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
