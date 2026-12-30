package control

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"gdac/internal/diagnostic"
	"gdac/internal/domain"
	"gdac/internal/packages"
)

const (
	Reserved      = "reserved"
	PublishFailed = "publish_failed"
	Published     = "published"
	Abandoned     = "abandoned"
	Released      = "released"
)

type Publication struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Operation string `json:"operation"`
	Error     string `json:"error,omitempty"`
	Digest    string `json:"digest,omitempty"`
}

func (p Publication) Holds() bool { return p.Status == Reserved || p.Status == PublishFailed }
func (r Replica) Reference() bool { return r.Origin == "link" || r.Origin == "publish" }

func (s *State) CheckReservation(ref string) error {
	for _, j := range s.Jobs {
		if j.Publications[ref].Holds() {
			return diagnostic.Errorf("version_reserved", "%s reserved by job %s", ref, j.ID)
		}
	}
	return nil
}

func (s *State) reserve(targets map[string]string, op string) (map[string]Publication, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	out := make(map[string]Publication, len(targets))
	for _, ref := range slices.Sorted(maps.Keys(targets)) {
		if err := domain.ValidateOutput(ref, targets[ref]); err != nil {
			return nil, err
		}
		if s.Catalog.Versions[ref] != nil {
			return nil, diagnostic.Errorf("version_conflict", "%s already published", ref)
		}
		if err := s.CheckReservation(ref); err != nil {
			return nil, err
		}
		out[ref] = Publication{Path: targets[ref], Status: Reserved, Operation: op}
	}
	return out, nil
}

func (j *Job) canPublish() bool {
	a := j.Latest()
	if j.Result != Succeeded || !j.Started || j.Allocation != nil || a == nil || !a.Released || a.Forgotten || a.Uncertain != "" {
		return false
	}
	return a.AllDone() && a.Main.OK() && (j.Spec.Commands.Finalize == "" || a.Finalize != nil && a.Finalize.OK())
}

func (s *State) editPublication(j *Job, a Action) error {
	if a.Kind != "abandon-publish" && !j.canPublish() {
		return errors.New("publication requires a successful job and confirmed release")
	}
	p, ok := j.Publications[a.Ref]
	if a.Kind == "publish" {
		if ok {
			return errors.New("publication already recorded for this job")
		}
		out, err := s.reserve(map[string]string{a.Ref: a.Output}, a.RequestID)
		if err != nil {
			return err
		}
		if j.Publications == nil {
			j.Publications = map[string]Publication{}
		}
		j.Publications[a.Ref] = out[a.Ref]
		return nil
	}
	if p.Status != PublishFailed {
		return errors.New("expected a failed publication")
	}
	if a.Kind == "retry-publish" {
		p.Status, p.Error, p.Operation = Reserved, "", a.RequestID
	} else {
		p.Status = Abandoned
	}
	j.Publications[a.Ref] = p
	return nil
}

// PublicationTask is derived only from a committed job. Workers report
// observations, never new catalog targets or a choice of storage path.
type PublicationTask struct {
	Job, Attempt, Ref, Path, Operation string
}
type PublicationResult struct {
	Task          PublicationTask
	Digest, Error string
	Size          int64
}

func (s *State) NextPublication(node string) *PublicationTask {
	for _, id := range s.keys() {
		j := s.Jobs[id]
		if len(j.Publications) == 0 || !j.canPublish() || j.Latest().Node != node {
			continue
		}
		for _, ref := range slices.Sorted(maps.Keys(j.Publications)) {
			p := j.Publications[ref]
			if p.Status == Reserved {
				return &PublicationTask{j.ID, j.Latest().ID, ref, p.Path, p.Operation}
			}
		}
	}
	return nil
}

// Delayed and duplicate observations carry no authority. A retry has a
// new operation ID. No response can affect a different producer.
func (s *State) ObservePublication(node string, r PublicationResult) {
	t := r.Task
	j := s.Jobs[t.Job]
	if j == nil || !j.canPublish() || j.Latest().Node != node || j.Latest().ID != t.Attempt {
		return
	}
	p := j.Publications[t.Ref]
	if p.Status != Reserved || p.Operation != t.Operation || p.Path != t.Path {
		return
	}
	if err := domain.ValidateOutput(t.Ref, p.Path); err != nil {
		return
	}
	problem := r.Error
	if problem == "" {
		if !packages.DigestOK(r.Digest) || r.Size < 0 {
			problem = "invalid output manifest"
		} else if s.Catalog.Versions[t.Ref] != nil {
			problem = "version already registered"
		} else if err := s.Catalog.Register(node, t.Ref, r.Digest, r.Size, Replica{Job: j.ID, Path: p.Path, Origin: "publish", LastUsed: time.Now().Unix()}); err != nil {
			problem = err.Error()
		}
	}
	if problem != "" {
		p.Status, p.Error = PublishFailed, fmt.Sprintf("%.512s", problem)
	} else {
		p.Status, p.Digest = Published, r.Digest
	}
	j.Publications[t.Ref] = p
	j.Revision++
}
