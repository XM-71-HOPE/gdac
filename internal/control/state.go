// Package control implements durable job transitions. Callers edit a fresh
// snapshot, then atomically commit it or discard it on a revision conflict.
package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gdac/internal/diagnostic"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/scheduler"
)

type Intent string

const (
	Run    Intent = "run"
	Pause  Intent = "pause"
	Cancel Intent = "cancel"
)

type Outcome string

const (
	Succeeded Outcome = "succeeded"
	Failed    Outcome = "failed"
	Cancelled Outcome = "cancelled"
)

type Phase string

const (
	Planned Phase = "planned" // No right to execute.
	Ready   Phase = "ready"   // Local preflight succeeded for this executor.
	Granted Phase = "granted" // Alternate launches are now forbidden.
	Running Phase = "running"
	Exited  Phase = "exited" // The complete execution unit has stopped.
	Sealed  Phase = "sealed" // Proven never started, with late execution fenced.
)

type Command struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Reason string `json:"reason,omitempty"`
	Phase  Phase  `json:"phase"`
	Owner  string `json:"owner,omitempty"`
	Code   int    `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (c Command) Done() bool    { return c.Phase == Exited || c.Phase == Sealed }
func (c Command) Begun() bool   { return c.Phase == Running || c.Phase == Exited }
func (c Command) Pending() bool { return c.Phase == Planned || c.Phase == Ready }
func (c Command) OK() bool      { return c.Phase == Exited && c.Code == 0 }

type Input struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

type Attempt struct {
	Runtime     string           `json:"runtime,omitempty"` // Resolved environment package, pinned for grants and resumes.
	Inputs      map[string]Input `json:"inputs,omitempty"`
	Instance    string           `json:"instance,omitempty"`
	ID          string           `json:"id"`
	Node        string           `json:"node"`
	GPUs        []string         `json:"gpus"`
	Main        Command          `json:"main"`
	Stops       []*Command       `json:"stops,omitempty"`
	Finalize    *Command         `json:"finalize,omitempty"`
	OnFailure   *Command         `json:"on_failure,omitempty"`
	StopFailed  bool             `json:"stop_failed,omitempty"` // failed while main was still alive
	Interrupted string           `json:"interrupted,omitempty"`
	Kill        bool             `json:"kill,omitempty"`
	Forgotten   bool             `json:"forgotten,omitempty"` // Administrative abandonment, without inferring process exit.
	Released    bool             `json:"released,omitempty"`  // local resource verification
	Uncertain   string           `json:"uncertain,omitempty"`
}

// Settled means GDAC no longer owes reconciliation for this attempt.
func (a *Attempt) Settled() bool { return a.Released || a.Forgotten }

func (a *Attempt) Stop() *Command {
	if len(a.Stops) == 0 {
		return nil
	}
	return a.Stops[len(a.Stops)-1]
}

// InterruptWait describes the last confirmed phase, without inferring
// progress from elapsed time or treating a successful hook as a release.
func (a *Attempt) InterruptWait() string {
	if a == nil || a.Settled() || a.Uncertain != "" || a.StopFailed || a.Kill {
		return ""
	}
	c := a.Stop()
	if c == nil {
		return ""
	}
	switch {
	case c.Phase == Planned:
		return "waiting for interrupt preflight"
	case c.Phase == Ready:
		return "waiting for interrupt authorization"
	case c.Phase == Granted:
		return "waiting for interrupt start confirmation"
	case c.Phase == Running:
		return "waiting for interrupt script"
	case c.OK() && !a.Main.Done():
		return "waiting for main command to exit"
	case c.OK() && a.AllDone():
		return "waiting for resource verification"
	}
	return ""
}

func (a *Attempt) Commands() []*Command {
	cmds := []*Command{&a.Main}
	cmds = append(cmds, a.Stops...)
	if a.Finalize != nil {
		cmds = append(cmds, a.Finalize)
	}
	if a.OnFailure != nil {
		cmds = append(cmds, a.OnFailure)
	}
	return cmds
}

type Job struct {
	Publications map[string]Publication `json:"publications,omitempty"`
	Generation   uint64                 `json:"generation,omitempty"`
	ID           string                 `json:"id"`
	Spec         domain.Spec            `json:"spec"`
	domain.Rank
	Intent     Intent                `json:"intent"`
	Started    bool                  `json:"started"`
	Result     Outcome               `json:"result,omitempty"`
	ClosedAt   int64                 `json:"closed_at,omitempty"` // Unix milliseconds, zero if open or unknown.
	Problem    string                `json:"problem,omitempty"`
	Attempts   []*Attempt            `json:"attempts,omitempty"`
	Inputs     map[string]Input      `json:"inputs,omitempty"`
	Instance   string                `json:"instance,omitempty"`
	Allocation *scheduler.Allocation `json:"allocation,omitempty"`
	Rejected   map[string]string     `json:"rejected,omitempty"`
	Revision   uint64                `json:"revision"`
}

func (j *Job) Latest() *Attempt {
	if len(j.Attempts) == 0 {
		return nil
	}
	return j.Attempts[len(j.Attempts)-1]
}

func (j *Job) Suspended() bool {
	a := j.Latest()
	return a != nil && a.Interrupted != "" && j.Result == ""
}

func (j *Job) Status() string {
	a := j.Latest()
	switch {
	case j.Result != "":
		return string(j.Result)
	case a != nil && a.Uncertain != "":
		return "unknown"
	case a != nil && a.Finalize != nil:
		return "finalizing"
	case j.Intent == Cancel:
		return "cancelling"
	case a != nil && a.Stop() != nil && (!a.Stop().Done() || a.Stop().OK() && !a.Settled()):
		return "interrupting"
	case a != nil && a.Main.Phase == Running:
		return "running"
	case a != nil && !a.Main.Done():
		return "starting"
	case j.Intent == Pause:
		return "paused"
	case j.Suspended() && j.Allocation != nil:
		return "preempted"
	default:
		return "queued"
	}
}

type Receipt struct {
	Fingerprint string `json:"fingerprint"`
	Job         string `json:"job"`
}

type State struct {
	Storage      map[string]*StorageOperation `json:"storage,omitempty"`
	NodePolicies map[string]NodePolicy        `json:"node_policies,omitempty"`
	Catalog      Catalog                      `json:"catalog"`
	Handoffs     map[string]*Handoff          `json:"handoffs,omitempty"`
	Sequence     uint64                       `json:"sequence"`
	Jobs         map[string]*Job              `json:"jobs"`
	Requests     map[string]Receipt           `json:"requests"`
}

func Decode(data []byte) (*State, error) {
	s := &State{Jobs: map[string]*Job{}, Requests: map[string]Receipt{}}
	if len(data) > 0 {
		if err := json.Unmarshal(data, s); err != nil {
			return nil, err
		}
		if s.Jobs == nil || s.Requests == nil {
			return nil, errors.New("incomplete control record")
		}
	}
	return s, nil
}

type Action struct {
	Ref         string           `json:"ref,omitempty"`
	Output      string           `json:"output,omitempty"`
	Node        *NodeEdit        `json:"node,omitempty"`
	Name        string           `json:"name,omitempty"`
	Description string           `json:"description,omitempty"`
	RequestID   string           `json:"request_id"`
	Kind        string           `json:"kind"`
	Job         string           `json:"job,omitempty"`
	Spec        *domain.Spec     `json:"spec,omitempty"`
	Priority    *domain.Priority `json:"priority,omitempty"`
	Preemptible *bool            `json:"preemptible,omitempty"`
	CanPreempt  *bool            `json:"can_preempt,omitempty"`
}

func (a Action) fingerprint() (string, error) {
	if !identity.ValidName(a.RequestID) {
		return "", errors.New("invalid request ID")
	}
	data, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}

// Older CLI --exclusive flags used requires.gpu.exclusive. Only swap
// that field on a copy of a GPU submission, never rewrite a stored receipt.
func (a Action) matchesExclusiveAlias(want string) bool {
	if a.Kind != "submit" || a.Spec == nil || a.Spec.Requires.GPU.VRAM <= 0 {
		return false
	}
	spec := *a.Spec
	r := &spec.Requires
	if (r.Exclusive == "") == (r.GPU.Exclusive == "") {
		return false
	}
	r.Exclusive, r.GPU.Exclusive = r.GPU.Exclusive, r.Exclusive
	a.Spec = &spec
	key, err := a.fingerprint()
	return err == nil && key == want
}

// Apply deduplicates user actions across retries, including submissions.
func (s *State) Apply(a Action) (*Job, error) {
	if a.Node != nil {
		return nil, errors.New("unexpected node settings in job action")
	}
	switch a.Kind {
	case "publish", "retry-publish", "abandon-publish":
		if a.Spec != nil || a.Name != "" || a.Priority != nil || a.Preemptible != nil || a.CanPreempt != nil || a.Ref == "" || a.Kind != "publish" && a.Output != "" {
			return nil, errors.New("invalid publication action")
		}
	default:
		if a.Output != "" || a.Ref != "" {
			return nil, errors.New("unexpected publication arguments")
		}
	}
	if a.Kind == "describe" {
		if a.Spec != nil || a.Name != "" || a.Priority != nil || a.Preemptible != nil || a.CanPreempt != nil {
			return nil, errors.New("describe only accepts a job reference and description")
		}
		if err := domain.ValidateDescription(a.Description); err != nil {
			return nil, err
		}
	} else if a.Description != "" {
		return nil, errors.New("use describe to edit a job or set spec.description on submit")
	}
	key, err := a.fingerprint()
	if err != nil {
		return nil, err
	}
	if r, ok := s.Requests[a.RequestID]; ok {
		if r.Job == "" || r.Fingerprint != key && !a.matchesExclusiveAlias(r.Fingerprint) {
			return nil, diagnostic.Errorf("request_id_conflict", "request ID already used for different parameters")
		}
		return s.Jobs[r.Job], nil
	}
	var j *Job
	if a.Kind == "submit" {
		if a.Spec == nil || a.Job != "" {
			return nil, errors.New("submit requires a job specification")
		}
		if err := a.Spec.Validate(); err != nil {
			return nil, err
		}
		spec := *a.Spec
		if err := s.availableName(spec.Name, ""); err != nil {
			return nil, err
		}
		if err := s.bindGPU(&spec); err != nil {
			return nil, err
		}
		if spec.Require, err = s.bind(spec.Require); err != nil {
			return nil, err
		}
		if spec.When, err = s.bind(spec.When); err != nil {
			return nil, err
		}
		pubs, err := s.reserve(spec.Publish, a.RequestID)
		if err != nil {
			return nil, err
		}
		s.Sequence++
		j = &Job{ID: s.newID(), Spec: spec, Publications: pubs, Intent: Run, Rank: domain.Rank{Priority: spec.Priority, Sequence: s.Sequence}}
		s.Jobs[j.ID] = j
	} else {
		j, err = ResolveJob(s.Jobs, a.Job)
		if err != nil {
			return nil, err
		}
		if a.Kind == "rename" {
			if err := s.availableName(a.Name, j.ID); err != nil {
				return nil, err
			}
		}
		if a.Kind == "publish" || a.Kind == "retry-publish" || a.Kind == "abandon-publish" {
			if err := s.editPublication(j, a); err != nil {
				return nil, err
			}
		} else if err := j.change(a); err != nil {
			return nil, err
		}
	}
	j.Revision++
	s.Requests[a.RequestID] = Receipt{key, j.ID}
	return j, nil
}

func (j *Job) change(a Action) error {
	t := j.Latest()
	if a.Kind == "cancel" && j.Intent == Cancel {
		return nil
	}
	if a.Kind == "kill" {
		if t == nil || t.Settled() || t.AllDone() {
			return errors.New("no active execution to kill")
		}
		t.Kill = true
		if t.Finalize == nil && t.OnFailure == nil {
			j.Intent = Cancel
		}
		return nil
	}
	if j.Result != "" || (t != nil && (t.Finalize != nil || t.OnFailure != nil)) {
		return diagnostic.Errorf("invalid_state", "job is closing or already closed")
	}
	switch a.Kind {
	case "rename":
		j.Spec.Name = a.Name
	case "describe":
		j.Spec.Description = a.Description
	case "policy":
		if a.Priority != nil {
			j.Priority = *a.Priority
		}
		if a.CanPreempt != nil {
			j.Spec.CanPreempt = a.CanPreempt
		}
		if a.Preemptible != nil {
			j.Spec.Preemptible = a.Preemptible
		}
	case "retry":
		if len(j.Rejected) == 0 {
			return errors.New("no rejected preparations to retry")
		}
		j.Rejected = nil
		j.Generation++
		j.Problem = ""
	case "retry-cancel":
		if j.Intent != Cancel || t == nil || !t.StopFailed || t.Stop() == nil || t.Stop().Reason != "cancel" || t.Main.Phase != Running || t.Uncertain != "" || t.Kill {
			return errors.New("no failed cancellation on a confirmed running attempt")
		}
		t.StopFailed = false
		j.Problem = ""
		j.interrupt("cancel")
	case "pause", "resume", "cancel":
		if j.Intent == Cancel {
			return diagnostic.Errorf("invalid_state", "cannot undo cancellation")
		}
		if a.Kind != "resume" && t != nil && !t.Main.Pending() && !t.Main.Done() && j.Spec.Commands.Interrupt == "" {
			return diagnostic.Errorf("not_interruptible", "this job has no interrupt and resume commands")
		}
		switch a.Kind {
		case "resume":
			j.Intent = Run
		case "pause":
			j.Intent = Pause
		case "cancel":
			j.Intent = Cancel
		}
		if t != nil && t.Main.Pending() && j.Intent != Run && !(j.Started && j.Intent == Cancel) {
			t.Main.Phase = Sealed
			t.Main.Detail = "withdrawn before grant"
			if j.Started {
				t.Interrupted = "pause"
			}
		}
		if j.Intent == Cancel && !j.Started && (t == nil || t.Main.Phase == Sealed) {
			j.close(Cancelled)
		}
	default:
		return fmt.Errorf("unknown action %q", a.Kind)
	}
	return nil
}

// WaitingFor checks monotone events and the current, verified state for when.
// Only existing jobs can be referenced at submission, so edges point backward.
func (s *State) WaitingFor(j *Job, live func(string) bool) string {
	if j.Started {
		return ""
	}
	for _, rule := range j.Spec.Require {
		id, event := domain.Dependency(rule)
		p := s.Jobs[id]
		if p == nil {
			return "missing dependency " + id
		}
		switch event {
		case "start":
			if p.Started {
				continue
			}
		case "closed":
			if p.Result != "" {
				continue
			}
		case "success":
			if p.Result == Succeeded {
				continue
			}
		}
		if p.Result != "" {
			return "blocked by " + id + ":" + event
		}
		return "waiting for " + id + ":" + event
	}
	for _, rule := range j.Spec.When {
		id, _, _ := strings.Cut(rule, ":")
		p := s.Jobs[id]
		if p == nil || p.Status() != "running" || !live(p.Latest().Node) {
			return "waiting for " + rule
		}
	}
	return ""
}
