package control

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gdac/internal/diagnostic"
	"gdac/internal/scheduler"
)

// Only explicitly edited fields override the node's own configuration.
// A non-nil, empty label list clears all node labels.
type NodePolicy struct {
	StorageLimit            *int64    `json:"storage_limit_bytes,omitempty"`
	MaxCPUOnlyJobs          *int      `json:"max_cpu_only_jobs,omitempty"`
	MaxParallelPreparations *int      `json:"max_parallel_preparations,omitempty"`
	PreparationLookahead    *int      `json:"preparation_lookahead,omitempty"`
	AutoGC                  *bool     `json:"auto_gc,omitempty"`
	InstanceRetention       string    `json:"instance_retention,omitempty"`
	Revision                uint64    `json:"revision"`
	Concurrent              *bool     `json:"concurrent,omitempty"`
	Backfill                *bool     `json:"backfill,omitempty"`
	AcceptAutoTransfer      *bool     `json:"accept_auto_transfer,omitempty"`
	Labels                  *[]string `json:"labels,omitempty"`
}

type NodeEdit struct {
	ID      string `json:"id"`
	Session string `json:"session,omitempty"`
	NodePolicy
}

func (p NodePolicy) ApplyTo(f *Facts) {
	f.Policy = &p
	if p.MaxCPUOnlyJobs != nil {
		f.Hardware.MaxCPUOnlyJobs = p.MaxCPUOnlyJobs
	}
	if p.Concurrent != nil {
		f.Hardware.Concurrent = *p.Concurrent
	}
	if p.Backfill != nil {
		f.Hardware.Backfill = *p.Backfill
	}
	if p.AcceptAutoTransfer != nil {
		f.DeclineAuto = !*p.AcceptAutoTransfer
	}
	if p.Labels != nil {
		f.Hardware.Labels = *p.Labels
	}
}

func (s *State) ApplyNodePolicy(a Action, f Fleet) error {
	e := a.Node
	if a.Kind != "node-policy" || e == nil || e.ID == "" || a.Output != "" || a.Ref != "" || a.Job != "" || a.Spec != nil || a.Name != "" || a.Description != "" || a.Priority != nil || a.CanPreempt != nil || a.Preemptible != nil {
		return errors.New("expected a node policy change")
	}
	key, err := a.fingerprint()
	if err != nil {
		return err
	}
	if old, ok := s.Requests[a.RequestID]; ok {
		if old.Fingerprint != key {
			return diagnostic.Errorf("request_id_conflict", "request ID already used for different parameters")
		}
		return nil
	}
	n, ok := f[e.ID]
	if !ok || n.Session == "" {
		return errors.New("choose an online node")
	}
	if n.Policy == nil {
		// Entry and Voter may only change the storage limit.
		other := e.NodePolicy
		other.StorageLimit = nil
		other.Revision = 0
		if e.StorageLimit == nil || other != (NodePolicy{}) {
			return errors.New("choose an online compute node")
		}
	}
	p := s.NodePolicies[e.ID]
	// A TUI toggle depends on the displayed value. Absolute CLI assignments
	// can omit the session and only touch the explicitly supplied fields.
	if e.Session != "" && (n.Session != e.Session || p.Revision != e.Revision) {
		return errors.New("node settings changed, review and try again")
	}
	if e.StorageLimit != nil {
		if *e.StorageLimit < 0 {
			return errors.New("storage limit must be nonnegative")
		}
		p.StorageLimit = e.StorageLimit
	}
	if e.StorageLimit == nil && e.Concurrent == nil && e.Backfill == nil && e.AcceptAutoTransfer == nil && e.Labels == nil && e.MaxCPUOnlyJobs == nil && e.MaxParallelPreparations == nil && e.PreparationLookahead == nil && e.AutoGC == nil && e.InstanceRetention == "" {
		return errors.New("no node settings supplied")
	}
	if e.MaxCPUOnlyJobs != nil {
		if *e.MaxCPUOnlyJobs < 0 {
			return errors.New("CPU-only limit must be nonnegative")
		}
		p.MaxCPUOnlyJobs = e.MaxCPUOnlyJobs
	}
	if e.MaxParallelPreparations != nil {
		if *e.MaxParallelPreparations < 1 {
			return errors.New("parallel preparation limit must be positive")
		}
		p.MaxParallelPreparations = e.MaxParallelPreparations
	}
	if e.PreparationLookahead != nil {
		if *e.PreparationLookahead < 0 {
			return errors.New("preparation lookahead must be nonnegative")
		}
		p.PreparationLookahead = e.PreparationLookahead
	}
	if e.AutoGC != nil {
		p.AutoGC = e.AutoGC
	}
	if e.InstanceRetention != "" {
		p.InstanceRetention = e.InstanceRetention
		if p.Retention() <= 0 {
			return errors.New("expected a positive retention duration, e.g. 7d or 24h")
		}
	}
	if e.Labels != nil {
		seen := map[string]bool{}
		for _, label := range *e.Labels {
			if label == "" || label != strings.TrimSpace(label) || strings.Contains(label, ",") || strings.IndexFunc(label, unicode.IsControl) >= 0 || seen[label] {
				return errors.New("expected unique, nonempty node labels")
			}
			seen[label] = true
		}
		p.Labels = e.Labels
	}
	if e.Concurrent != nil && !*e.Concurrent || e.Labels != nil || e.MaxCPUOnlyJobs != nil {
		if s.Handoffs[e.ID] != nil {
			return errors.New("wait for the current preemption to finish")
		}
		claims := scheduler.Allocations{}
		for _, id := range s.keys() {
			j := s.Jobs[id]
			if t := j.Latest(); t == nil || t.Node != e.ID {
				continue
			}
			if j.Allocation != nil {
				claims[id] = *j.Allocation
			}
			if e.MaxCPUOnlyJobs != nil && *e.MaxCPUOnlyJobs == 0 && j.Started && j.Result == "" && j.Spec.Requires.GPU.IsZero() {
				return fmt.Errorf("CPU-only slot required by %s", j.Spec.Name)
			}
			// Even a manually paused job must be able to resume on its node.
			if e.Labels != nil && (j.Allocation != nil || j.Started && j.Result == "") {
				for _, label := range j.Spec.Requires.Node.Labels {
					if slices.Contains(n.Hardware.Labels, label) && !slices.Contains(*e.Labels, label) {
						return fmt.Errorf("label %q is required by %s", label, j.Spec.Name)
					}
				}
			}
		}
		if e.MaxCPUOnlyJobs != nil {
			count, err := claims.CPUOnlyPeak()
			if err != nil || count > *e.MaxCPUOnlyJobs {
				return errors.New("current allocations require more CPU-only slots")
			}
		}
		if e.Concurrent != nil && !*e.Concurrent {
			if err := claims.CheckSharing(false); err != nil {
				return errors.New("current allocations still require sharing")
			}
		}
	}
	if e.Concurrent != nil {
		p.Concurrent = e.Concurrent
	}
	if e.Backfill != nil {
		p.Backfill = e.Backfill
	}
	if e.AcceptAutoTransfer != nil {
		p.AcceptAutoTransfer = e.AcceptAutoTransfer
	}
	p.Revision++
	if s.NodePolicies == nil {
		s.NodePolicies = map[string]NodePolicy{}
	}
	s.NodePolicies[e.ID] = p
	s.Requests[a.RequestID] = Receipt{Fingerprint: key}
	return nil
}

func (p *NodePolicy) Retention() time.Duration {
	if p == nil || p.InstanceRetention == "" {
		return 7 * 24 * time.Hour
	}
	if days, ok := strings.CutSuffix(p.InstanceRetention, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 16)
		if err != nil {
			return 0
		}
		return time.Duration(n) * 24 * time.Hour
	}
	d, err := time.ParseDuration(p.InstanceRetention)
	if err != nil {
		return 0
	}
	return d
}
func (p *NodePolicy) AutomaticGC() bool { return p == nil || p.AutoGC == nil || *p.AutoGC }
func (p *NodePolicy) Parallel() int {
	if p != nil && p.MaxParallelPreparations != nil {
		return *p.MaxParallelPreparations
	}
	return 1
}
func (p *NodePolicy) Lookahead() int {
	if p != nil && p.PreparationLookahead != nil {
		return *p.PreparationLookahead
	}
	return 1
}
