package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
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

func (s *server) paths(j *control.Job) (map[string]string, error) {
	if len(j.Inputs) > 0 {
		return nil, errors.New("no verified input mapping")
	}
	return nil, nil
}

func (s *server) updateFacts(ctx context.Context, st *control.State) {
	for len(s.completed) > 0 {
		done := <-s.completed
		s.preparing[done.id] = done.result
	}
	if time.Now().UnixMilli()-s.facts.SampledAt >= 2000 {
		s.facts.Hardware = s.hardware(ctx)
		s.facts.SampledAt = time.Now().UnixMilli()
	}
	out := map[string]control.Preparation{}
	for _, id := range slices.Sorted(maps.Keys(st.Jobs)) {
		j := st.Jobs[id]
		if j.Result != "" || j.Intent == control.Pause || j.Spec.Requires.Node.ID != "" && j.Spec.Requires.Node.ID != s.cfg.ID {
			continue
		}
		if j.Started {
			if j.Latest().Node != s.cfg.ID {
				continue
			}
			p := control.Preparation{Instance: j.Instance, Inputs: j.Inputs}
			if _, err := s.executor.Backend.CheckInstance(j.Instance, j.ID); err != nil && !errors.Is(err, os.ErrNotExist) {
				p.Problem = err.Error()
			}
			out[id] = p
			continue
		}
		if len(j.Spec.Requires.Packages) > 0 || j.Spec.Environment.Package != "" {
			out[id] = control.Preparation{Problem: "package not available"}
			continue
		}
		instance := fmt.Sprintf("%s-g%d", id, j.Generation)
		if p, ok := s.preparing[instance]; ok {
			out[id] = p
			continue
		}
		s.preparing[instance] = control.Preparation{Problem: "preparing environment"}
		out[id] = s.preparing[instance]
		i := runtime.Instance{ID: instance, Job: id, Env: j.Spec.Environment}
		go func() {
			p := control.Preparation{Instance: instance}
			if err := s.executor.Prepare(ctx, i); err != nil {
				p = control.Preparation{Failed: true, Problem: err.Error()}
			}
			select {
			case s.completed <- prepared{instance, p}:
			case <-ctx.Done():
			}
		}()
	}
	s.facts.Prepared = out
}
