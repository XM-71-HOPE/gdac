package control

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gdac/internal/diagnostic"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

// PreflightReport contains catalog predictions only. Nothing in this report
// can be used as a preparation record or a grant to execute.
type PreflightReport struct {
	Nodes map[string]NodeCheck `json:"nodes"`
}

type NodeCheck struct {
	Code   string                `json:"code"`
	Result string                `json:"result"` // ready, transferable, blocked, unknown
	Reason string                `json:"reason"`
	Inputs map[string]InputCheck `json:"inputs,omitempty"`
}

type InputCheck struct {
	ExpectedFrom map[string]string `json:"expected_from,omitempty"`
	Name         string            `json:"name"`
	Constraint   string            `json:"constraint"`
	Code         string            `json:"code"`
	Version      string            `json:"version,omitempty"`
	Source       string            `json:"source,omitempty"`
}

// Messages preserves the original check API and CLI JSON shape.
func (p PreflightReport) Messages() map[string]string {
	out := make(map[string]string, len(p.Nodes))
	for id, n := range p.Nodes {
		out[id] = n.Reason
	}
	return out
}

func (c *Catalog) checkInput(r domain.PackageRequirement, node string, auto bool, online Fleet) InputCheck {
	i := InputCheck{Name: r.Name, Constraint: r.Version}
	if v := c.pick(r, node, false, online); v != nil {
		i.Code, i.Version, i.Source = "local", v.Version, node
		return i
	}
	switch {
	case !auto:
		i.Code = "missing_local"
	case online[node].DeclineAuto:
		i.Code = "destination_disabled"
	case c.NoAuto[r.Name]:
		i.Code = "package_disabled"
	default:
		if v := c.pick(r, node, true, online); v != nil {
			i.Code, i.Version, i.Source = "transfer", v.Version, c.source(v.Ref(), node, online)
		} else {
			i.Code = "no_source"
		}
	}
	return i
}

// PreflightNode checks a new submission against confirmed online nodes.
// Busy hardware is evaluated at idle capacity. Unlike CheckNode, it can
// identify remote inputs, so it must never gate execution.
func (s *State) PreflightNode(j *Job, id string, online Fleet) NodeCheck {
	n := online[id].Hardware
	n.ID = id
	r := j.placementRequirements()
	set, err := s.GPUSet(j)
	if err != nil {
		code := diagnostic.Code(err, "gpu_reference")
		result := "blocked"
		if code == "gpu_start_pending" {
			result = "unknown"
		}
		return NodeCheck{Result: result, Code: code, Reason: err.Error()}
	}
	if set != nil && set.Node != id {
		return NodeCheck{Result: "blocked", Code: "gpu_node", Reason: fmt.Sprintf("same_as requires node %q", set.Node)}
	}
	if r.Node.ID != "" && id != r.Node.ID {
		return NodeCheck{Result: "blocked", Code: "node_id", Reason: fmt.Sprintf("requires node %q", r.Node.ID)}
	}
	if n.Unavailable != "" {
		return NodeCheck{Result: "unknown", Code: "resource_unavailable", Reason: n.Unavailable}
	}
	if err := n.MatchesPlacement(r, set); err != nil {
		check := NodeCheck{Result: "blocked", Code: "hardware", Reason: err.Error()}
		if why, ok := err.(*scheduler.MatchError); ok {
			check.Code = why.Code
			if why.Code == "gpu_unverified" {
				check.Result = "unknown"
			}
		}
		return check
	}
	if why := s.runtimeProblem(j, id, online[id]); why != "" {
		return NodeCheck{Result: "blocked", Code: "runtime_unavailable", Reason: why}
	}
	req := j.Requirements()
	check := NodeCheck{Result: "ready", Code: "local", Inputs: make(map[string]InputCheck, len(req))}
	var candidates, missing []string
	for _, alias := range slices.Sorted(maps.Keys(req)) {
		i := s.Catalog.checkInput(req[alias], id, j.Spec.AutoTransfer, online)
		check.Inputs[alias] = i
		if i.Version != "" {
			label := alias + "=" + i.Name + "@" + i.Version
			if i.Code == "transfer" {
				check.Result, check.Code = "transferable", "transfer"
				label += " (transfer from " + i.Source + ")"
			}
			candidates = append(candidates, label)
			continue
		}
		why := strings.TrimSpace("missing " + i.Name + " " + i.Constraint)
		switch i.Code {
		case "destination_disabled":
			why += " (destination disables auto-transfer)"
		case "package_disabled":
			why += " (package disables auto-transfer)"
		case "no_source":
			why += " (no compatible online source)"
		}
		if len(req) > 1 || j.Spec.AutoTransfer {
			why = alias + ": " + why
		}
		for _, producer := range s.keys() {
			if producer == j.ID {
				continue
			}
			job := s.Jobs[producer]
			for _, ref := range slices.Sorted(maps.Keys(job.Publications)) {
				p := job.Publications[ref]
				name, version, _ := strings.Cut(ref, "@")
				if name != i.Name || !p.Holds() || !req[alias].Matches(version) {
					continue
				}
				if i.ExpectedFrom == nil {
					i.ExpectedFrom = map[string]string{}
				}
				i.ExpectedFrom[ref] = producer
				why += fmt.Sprintf(" (%s %s by job %s)", ref, p.Status, producer)
			}
		}
		check.Inputs[alias] = i
		missing = append(missing, why)
	}
	if len(missing) > 0 {
		check.Result, check.Code, check.Reason = "blocked", "missing_inputs", strings.Join(missing, ". ")
		if len(candidates) > 0 {
			check.Reason += ". Catalog candidates: " + strings.Join(candidates, ", ")
		}
		return check
	}
	kind := j.Spec.Environment.Runtime
	if kind == "" {
		kind = "native"
	}
	if j.Spec.Environment.Package != "" {
		kind = j.Spec.Environment.Package
	}
	check.Reason = "hardware matches"
	if len(candidates) > 0 {
		check.Reason += ". Catalog candidates: " + strings.Join(candidates, ", ")
	}
	check.Reason += fmt.Sprintf(". Files and %s environment unverified", kind)
	return check
}
