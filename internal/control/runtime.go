package control

import "fmt"

const (
	RuntimeAvailable    = "available"
	RuntimeUnavailable  = "unavailable"
	RuntimeUnconfigured = "unconfigured"

	// InstanceUnavailable is a transient preparation report. Like a missing
	// runtime it can withdraw a pending main, never a grant or a live hook.
	InstanceUnavailable = "original instance backend unavailable"
	runtimeWithdrawn    = "runtime unavailable before execution"
)

// RuntimeStatus describes a local probe. Backend and Reason are diagnostics.
// They neither select an isolation method nor authorize a command.
type RuntimeStatus struct {
	Status  string `json:"status"`
	Backend string `json:"backend,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// RuntimeIssue checks an inline or resolved environment against the last
// probe. Older nodes publish no runtime inventory and still require the
// ordinary per-job preparation. A partial inventory grants no such exception.
func (f Facts) RuntimeIssue(name string) string {
	if f.Runtimes == nil {
		return ""
	}
	if name == "" {
		name = "native"
	}
	r, ok := f.Runtimes[name]
	if !ok {
		return fmt.Sprintf("%s runtime not reported", name)
	}
	if r.Status == RuntimeAvailable {
		return ""
	}
	status := RuntimeUnavailable
	if r.Status == RuntimeUnconfigured {
		status = RuntimeUnconfigured
	}
	if r.Reason != "" {
		return fmt.Sprintf("%s runtime %s: %s", name, status, r.Reason)
	}
	return fmt.Sprintf("%s runtime %s", name, status)
}

func (f Facts) runtimeName(j *Job) string {
	if e := j.Spec.Environment; e.Package == "" {
		if e.Runtime == "" {
			return "native"
		}
		return e.Runtime
	}
	if a := j.Latest(); a != nil && (j.Started || j.Allocation != nil) && a.Runtime != "" {
		return a.Runtime
	}
	if p := f.Prepared[j.ID]; j.Started || p.Generation == j.Generation {
		return p.Runtime
	}
	return ""
}

// RuntimeProblem must not assume an unresolved environment package needs
// Native. Its definition determines the runtime once verified on this node.
func (f Facts) RuntimeProblem(j *Job) string {
	if name := f.runtimeName(j); name != "" {
		if why := f.RuntimeIssue(name); why != "" {
			return why
		}
		p := f.Prepared[j.ID]
		if p.Problem == InstanceUnavailable {
			pinned := j.Started || j.Allocation != nil
			if pinned && p.Instance != "" && p.Instance == j.Instance || !pinned && p.Generation == j.Generation {
				return InstanceUnavailable
			}
		}
		return ""
	}
	if f.Runtimes != nil {
		for _, r := range f.Runtimes {
			if r.Status == RuntimeAvailable {
				return ""
			}
		}
		return "no runtime available"
	}
	return ""
}

func (s *State) runtimeProblem(j *Job, node string, f Facts) string {
	why := f.RuntimeProblem(j)
	if why == "" || j.Spec.Environment.Package == "" || j.Started || j.Allocation != nil {
		return why
	}
	// Before the first assignment, a newer compatible local replica may
	// select a different runtime. Do not block preparation on an old report.
	if p := f.Prepared[j.ID]; p.Runtime != "" && p.Generation == j.Generation {
		v := s.Catalog.pick(j.Spec.Environment.Requirement(), node, false, nil)
		if v == nil || v.Input != p.Inputs["gdac-environment"] {
			f.Prepared = nil
			return f.RuntimeProblem(j)
		}
	}
	return why
}
