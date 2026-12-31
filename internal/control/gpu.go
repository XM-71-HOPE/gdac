package control

import (
	"fmt"
	"slices"

	"gdac/internal/diagnostic"
	"gdac/internal/scheduler"
)

// GPUSet derives a placement from the replicated attempt history. No extra
// start event or mutable pointer to the latest attempt has to be persisted.
func (s *State) GPUSet(j *Job) (*scheduler.GPUSet, error) {
	ref := j.Spec.Requires.GPU.SameAs
	if ref == "" || ref == "self" && !j.Started {
		return nil, nil
	}
	source := j
	if ref != "self" {
		source = s.Jobs[ref]
		if source == nil {
			return nil, diagnostic.Errorf("gpu_reference", "missing same_as job %s", ref)
		}
	}
	if !source.Started {
		if source.Result != "" {
			return nil, diagnostic.Errorf("gpu_start_missing", "blocked: same_as job %s closed without a confirmed start", ref)
		}
		return nil, diagnostic.Errorf("gpu_start_pending", "waiting for first start of same_as job %s", ref)
	}
	for _, a := range source.Attempts {
		if !a.Main.Begun() {
			continue
		}
		// An incomplete history is not permission to use a later resume.
		if a.Main.Kind != "start" || a.Node == "" || len(a.GPUs) == 0 {
			break
		}
		ids := slices.Clone(a.GPUs)
		slices.Sort(ids)
		if ids[0] == "" || len(slices.Compact(ids)) != len(a.GPUs) {
			break
		}
		return &scheduler.GPUSet{Node: a.Node, UUIDs: ids}, nil
	}
	return nil, diagnostic.Errorf("gpu_start_missing", "blocked: no confirmed first GPU placement for same_as job %s", ref)
}

// A prepared command cannot bypass the constraint, even if the node reports
// readiness for an obsolete assignment.
func (s *State) checkGPUGrant(j *Job, a *Attempt) error {
	set, err := s.GPUSet(j)
	if err != nil || set == nil {
		return err
	}
	ids := slices.Clone(a.GPUs)
	slices.Sort(ids)
	if set.Node != a.Node || !slices.Equal(ids, set.UUIDs) {
		return fmt.Errorf("same_as requires GPUs %v on %s", set.UUIDs, set.Node)
	}
	return nil
}
