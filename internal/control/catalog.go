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
	"gdac/internal/scheduler"
)

type Replica struct {
	Job          string             `json:"job,omitempty"`
	Integrity    packages.Integrity `json:"integrity,omitempty"`
	Availability string             `json:"availability,omitempty"`
	Origin       string             `json:"origin"`         // link, publish, import, manual, auto
	Path         string             `json:"path,omitempty"` // absolute for links, relative to outputs for publications
	Invalid      string             `json:"invalid,omitempty"`
	Pinned       bool               `json:"pinned,omitempty"`
	LastUsed     int64              `json:"last_used"`
}

// RecordCheck retains the last conclusive observation during an outage.
// Invalid still blocks use by the scheduler until verification succeeds.
func (r *Replica) RecordCheck(integrity packages.Integrity, detail string) {
	r.Invalid = detail
	if integrity == packages.Healthy && detail == "" || integrity.Broken() && detail != "" {
		r.Integrity = integrity
		r.Availability = "available"
		return
	}
	if r.Integrity == "" {
		r.Integrity = packages.Unknown
	}
	r.Availability = "unavailable"
	if detail == "" {
		r.Invalid = "verification unavailable"
	}
}

type Version struct {
	Input
	Size     int64              `json:"size"`
	Replicas map[string]Replica `json:"replicas"`
}

type Transfer struct {
	ErrorCode string `json:"error_code,omitempty"`
	ID        string `json:"id"`
	Ref       string `json:"ref"`
	Digest    string `json:"digest"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Job       string `json:"job,omitempty"`
	Done      bool   `json:"done"`
	Error     string `json:"error,omitempty"`
}

type Protection struct {
	Verifier string `json:"verifier,omitempty"`
	Boot     string `json:"boot"`
	ID       string `json:"id"`
	Ref      string `json:"ref"`
	Target   string `json:"target"`
	Keep     string `json:"keep"`
}

type Catalog struct {
	Versions  map[string]*Version   `json:"versions,omitempty"`
	NoAuto    map[string]bool       `json:"no_auto,omitempty"`
	Transfers map[string]*Transfer  `json:"transfers,omitempty"`
	Pruning   map[string]Protection `json:"pruning,omitempty"`
}

func (c *Catalog) Register(node, ref, digest string, size int64, r Replica) error {
	name, version, err := packages.ParseRef(ref)
	if err != nil {
		return err
	}
	if !packages.DigestOK(digest) || size < 0 {
		return errors.New("invalid package data")
	}
	if _, ok := c.Pruning[digest]; ok {
		return errors.New("cleanup in progress")
	}
	if c.Versions == nil {
		c.Versions = map[string]*Version{}
	}
	v := c.Versions[ref]
	if v == nil {
		v = &Version{Input: Input{name, version, digest}, Size: size, Replicas: map[string]Replica{}}
		c.Versions[ref] = v
	}
	if v.Digest != digest || v.Size != size {
		return diagnostic.Errorf("version_conflict", "%s was already published with a different manifest", ref)
	}
	if prev, ok := v.Replicas[node]; ok {
		if prev.Invalid == "" && !prev.Reference() && prev.Origin != "auto" {
			return nil
		}
		r.Pinned = prev.Pinned
	}
	if r.Invalid == "" {
		r.RecordCheck(packages.Healthy, "")
	}
	v.Replicas[node] = r
	return nil
}

func (c *Catalog) Available(ref, node string) bool {
	v := c.Versions[ref]
	if v == nil {
		return false
	}
	r, ok := v.Replicas[node]
	return ok && r.Invalid == "" && c.Pruning[v.Digest].Target != node
}

func (c *Catalog) pick(r domain.PackageRequirement, node string, remote bool, f Fleet) *Version {
	var best *Version
	for ref, v := range c.Versions {
		if r.Name != v.Name || !r.Matches(v.Version) || best != nil && domain.CompareVersions(best.Version, v.Version) >= 0 {
			continue
		}
		if remote {
			if c.NoAuto[v.Name] || c.source(ref, node, f) == "" {
				continue
			}
		} else if !c.Available(ref, node) {
			continue
		}
		best = v
	}
	return best
}

func (c *Catalog) source(ref, target string, f Fleet) string {
	v := c.Versions[ref]
	if v == nil || c.Pruning[v.Digest].ID != "" {
		return ""
	}
	for _, node := range slices.Sorted(maps.Keys(v.Replicas)) {
		if node != target && f[node].Session != "" && !f[node].TransferUnavailable && c.Available(ref, node) {
			return node
		}
	}
	return ""
}

func (i Input) Ref() string { return i.Name + "@" + i.Version }

func (j *Job) Requirements() map[string]domain.PackageRequirement {
	req := maps.Clone(j.Spec.Requires.Packages)
	if j.Spec.Environment.Package != "" {
		if req == nil {
			req = map[string]domain.PackageRequirement{}
		}
		req["gdac-environment"] = j.Spec.Environment.Requirement()
	}
	return req
}

// Resolve pins concrete immutable inputs for one candidate. A started job
// can only repair its original exact versions.
func (c *Catalog) Resolve(j *Job, node string, allowRemote bool, f Fleet) (map[string]Input, []string, error) {
	var inputs map[string]Input
	var missing []string
	req := j.Requirements()
	for _, alias := range slices.Sorted(maps.Keys(req)) {
		r := req[alias]
		if j.Started {
			locked, ok := j.Inputs[alias]
			if !ok {
				return nil, nil, errors.New("locked input missing")
			}
			r.Version = locked.Version
		}
		v := c.pick(r, node, false, f)
		if v == nil && allowRemote {
			v = c.pick(r, node, true, f)
			if v != nil {
				missing = append(missing, v.Ref())
			}
		}
		if v == nil {
			return nil, nil, fmt.Errorf("missing %s %s", r.Name, r.Version)
		}
		if j.Started && v.Input != j.Inputs[alias] {
			return nil, nil, fmt.Errorf("locked input %s changed", alias)
		}
		if inputs == nil {
			inputs = map[string]Input{}
		}
		inputs[alias] = v.Input
	}
	return inputs, missing, nil
}

func (c *Catalog) Request(ref, node, job string, f Fleet) (*Transfer, error) {
	v := c.Versions[ref]
	if v == nil {
		return nil, fmt.Errorf("unknown version %q", ref)
	}
	if _, ok := f[node]; !ok {
		return nil, fmt.Errorf("target %s is offline", node)
	}
	if f[node].TransferUnavailable {
		return nil, fmt.Errorf("target %s is not ready for package transfers", node)
	}
	if job != "" && (c.NoAuto[v.Name] || f[node].DeclineAuto) {
		return nil, errors.New("automatic transfer disabled")
	}
	if c.Available(ref, node) {
		return &Transfer{Ref: ref, Target: node, Digest: v.Digest, Done: true}, nil
	}
	for _, t := range c.Transfers {
		if !t.Done && t.Ref == ref && t.Target == node {
			return t, nil
		}
	}
	src := c.source(ref, node, f)
	if src == "" {
		return nil, diagnostic.Errorf("no_transfer_source", "no verified online source for %s", ref)
	}
	if c.Transfers == nil {
		c.Transfers = map[string]*Transfer{}
	}
	id := fmt.Sprintf("transfer-%d", len(c.Transfers)+1)
	t := &Transfer{ID: id, Ref: ref, Digest: v.Digest, Source: src, Target: node, Job: job}
	c.Transfers[id] = t
	return t, nil
}

func (s *State) autoTransfers(f Fleet, p scheduler.Plan) {
	busyNode, used := map[string]bool{}, map[string]bool{}
	for _, d := range p.Dispatches {
		busyNode[d.Node], used[d.Job] = true, true
	}
	for _, t := range s.Catalog.Transfers {
		if !t.Done && t.Job != "" {
			used[t.Job] = true
		}
	}
	snap, _ := s.Build(f)
	ids := s.keys()
	slices.SortStableFunc(ids, func(a, b string) int { return s.Jobs[a].Rank.Compare(s.Jobs[b].Rank) })
	for _, n := range snap.Nodes {
		if busyNode[n.ID] || f[n.ID].DeclineAuto || n.Unavailable != "" || s.Handoffs[n.ID] != nil {
			continue
		}
		for _, id := range ids {
			j := s.Jobs[id]
			if used[id] || !j.Spec.AutoTransfer || j.Result != "" || j.Intent == Pause || s.WaitingFor(j, f.Live) != "" || j.Rejected[n.ID] != "" {
				continue
			}
			if j.Allocation != nil && !j.Suspended() || j.Started && j.Latest().Node != n.ID {
				continue
			}
			if s.runtimeProblem(j, n.ID, f[n.ID]) != "" {
				continue
			}
			set, err := s.GPUSet(j)
			if err != nil || set != nil && n.MatchesPlacement(j.placementRequirements(), set) != nil {
				continue
			}
			_, missing, err := s.Catalog.Resolve(j, n.ID, true, f)
			if err != nil || len(missing) == 0 {
				continue
			}
			// Probe without any new preemption, removing only the candidate's
			// own claim if the entire original allocation can already return.
			probe := n
			probe.Allocations = maps.Clone(n.Allocations)
			for job, a := range probe.Allocations {
				a.CanPreempt = false
				a.CanYield = false
				a.Held = true
				probe.Allocations[job] = a
			}
			single := scheduler.Snapshot{}
			if a, ok := probe.Allocations[id]; ok {
				a.Held = false
				probe.Allocations[id] = a
			} else {
				single.Queue = []scheduler.Request{{ID: id, Requires: j.placementRequirements(), GPUSet: set}}
			}
			single.Nodes = []scheduler.Node{probe}
			check, err := scheduler.Schedule(single)
			if err != nil || len(check.Dispatches) != 1 || check.Dispatches[0].Job != id {
				continue
			}
			for _, ref := range missing {
				_, _ = s.Catalog.Request(ref, n.ID, id, f)
			}
			used[id] = true
			break
		}
	}
}

// PruneCandidate is conservative about unacknowledged operations. The
// caller installs a replicated protection before asking the keeper to verify.
func (s *State) PruneCandidate(ref, node string, f Fleet, auto bool, before time.Time) (string, string) {
	if why := s.ReplicaProtection(ref, node, auto, before); why != "" {
		return "", why
	}
	c := s.Catalog
	v := c.Versions[ref]
	why := "no other complete online replica on a voting node"
	for _, other := range slices.Sorted(maps.Keys(v.Replicas)) {
		if other == node || f[other].Ephemeral || f[other].Session == "" || !c.Available(ref, other) {
			continue
		}
		if v.Replicas[other].Reference() {
			why = "external copy was verified but remains writable"
			continue
		}
		return other, ""
	}
	return "", why
}

// ReplicaProtection covers both physical removal and registration-only
// forgetting. Only physical removal additionally requires a protected copy.
func (s *State) ReplicaProtection(ref, node string, auto bool, before time.Time) string {
	c := s.Catalog
	v := c.Versions[ref]
	if v == nil {
		return "no such version"
	}
	r, ok := v.Replicas[node]
	if !ok {
		return "not on this node"
	}
	if r.Origin == "publish" {
		return "job output, use package unlink"
	}
	if r.Origin == "link" {
		return "external directory"
	}
	if auto && r.Origin != "auto" {
		return "not automatic"
	}
	if r.Pinned {
		return "pinned"
	}
	if r.LastUsed > before.Unix() {
		return "recently used"
	}
	if c.Pruning[v.Digest].ID != "" {
		return "cleanup pending"
	}
	for _, t := range c.Transfers {
		if !t.Done && t.Digest == v.Digest {
			return "transfer in progress"
		}
	}
	for _, j := range s.Jobs {
		if j.Result != "" && (j.Latest() == nil || j.Latest().Settled()) {
			continue
		}
		for _, i := range j.Inputs {
			if i.Digest == v.Digest && j.Latest() != nil && j.Latest().Node == node {
				return "used by " + j.ID
			}
		}
		if !j.Started {
			for _, r := range j.Requirements() {
				if r.Name == v.Name && r.Matches(v.Version) {
					return "possible preparation for " + j.ID
				}
			}
		}
	}
	return ""
}

// TouchInputs updates retention only for a new assignment or confirmed release.
// Scheduling itself stays independent of wall time.
func (c *Catalog) TouchInputs(a *Attempt, now int64) {
	for _, i := range a.Inputs {
		v := c.Versions[i.Ref()]
		if v == nil || v.Input != i {
			continue
		}
		if r, ok := v.Replicas[a.Node]; ok && r.LastUsed < now {
			r.LastUsed = now
			v.Replicas[a.Node] = r
		}
	}
}
