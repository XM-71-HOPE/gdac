package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/packages"
	"gdac/internal/runcheck"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
)

// A worker never reads the replicated record or writes a replacement job.
// Only observations are returned. The gateway derives the node from mTLS.
type workerPoll struct {
	Scratch []string `json:",omitempty"`
	storageReports
	Facts    control.Facts
	Evidence []attemptEvidence
}
type attemptEvidence struct {
	Job, Attempt string
	Revision     uint64
	Reports      []control.Report
	Uncertain    string
	Released     bool
}
type remoteView struct {
	Scratch     map[string]runtime.ScratchOwner `json:",omitempty"`
	Publication *control.PublicationTask        `json:",omitempty"`
	Policy      *control.NodePolicy             `json:",omitempty"`
	Prepare     []string                        `json:",omitempty"`
	GPUSets     map[string]*scheduler.GPUSet    `json:",omitempty"`
	Storage     *control.StorageOperation       `json:",omitempty"`
	State       control.State
	Labels      []string
	Gateways    map[string]string
	Peers       map[string]cluster.Participant
	Retired     bool
}
type invalidReplica struct {
	Integrity packages.Integrity `json:",omitempty"`
	Input     control.Input
	Previous  control.Replica
	Reason    string
}

func (s *server) workerRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutPrefix(r.TLS.PeerCertificates[0].Subject.CommonName, "node-")
	if !ok || !identity.ValidName(id) {
		http.Error(w, "worker certificate required", 403)
		return
	}
	ctx := r.Context()
	var poll workerPoll
	var invalid invalidReplica
	var instances map[string]string
	var clientID string
	var export exportRequest
	switch r.URL.Path {
	case "/v1/worker/poll":
		if !readJSON(w, r, &poll) {
			return
		}
		if len(poll.Scratch) > scratchBatchSize {
			http.Error(w, "too many scratch lookups", 400)
			return
		}
	case "/v1/worker/invalid":
		if !readJSON(w, r, &invalid) {
			return
		}
	case "/v1/worker/export":
		if !readJSON(w, r, &export) {
			return
		}
	case "/v1/worker/authorize", "/v1/worker/authorize-roots":
		if !readJSON(w, r, &clientID) {
			return
		}
	case "/v1/worker/instances":
		if !readJSON(w, r, &instances) {
			return
		}
	case "/v1/worker/view", "/v1/worker/leave", "/v1/worker/publication":
	default:
		http.NotFound(w, r)
		return
	}
	for {
		st, v, err := s.state(ctx)
		if err != nil || v.Network.Nodes[s.cfg.ID].Phase != cluster.Active {
			http.Error(w, "gateway unavailable", 503)
			return
		}
		p := v.Network.Nodes[id]
		if p.Kind() != cluster.Worker && !(p.Kind() == cluster.Entry && (r.URL.Path == "/v1/worker/export" || r.URL.Path == "/v1/worker/authorize-roots")) {
			http.Error(w, "worker membership required", 403)
			return
		}
		if p.Phase == cluster.Removed && r.URL.Path == "/v1/worker/poll" {
			respond(w, remoteView{Retired: true})
			return
		}
		if p.Phase != cluster.Active {
			http.Error(w, "inactive worker", 403)
			return
		}
		if r.URL.Path == "/v1/worker/publication" {
			s.receivePublication(w, r, id)
			return
		}
		if r.URL.Path == "/v1/worker/export" {
			respond(w, exportReplica(st, v, id, export))
			return
		}
		if r.URL.Path == "/v1/worker/instances" {
			respond(w, cleanupEvidence(st, id, instances))
			return
		}
		if r.URL.Path == "/v1/worker/authorize" || r.URL.Path == "/v1/worker/authorize-roots" {
			online := r.URL.Path == "/v1/worker/authorize" || v.Confirmed(id, time.Now().UnixMilli())
			respond(w, online && v.Network.Allows(clientID, cluster.Operator))
			return
		}
		if r.URL.Path == "/v1/worker/leave" {
			if err = retire(st, &v.Network, id); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
		} else if _, pending := v.Network.Tickets[id]; pending && r.URL.Path == "/v1/worker/poll" {
			delete(v.Network.Tickets, id)
		} else {
			f, err := fleet(v, st)
			if err != nil {
				http.Error(w, err.Error(), 503)
				return
			}
			switch r.URL.Path {
			case "/v1/worker/view":
				respond(w, scopedView(st, v, id, f, false))
				return
			case "/v1/worker/invalid":
				if !markInvalid(st, id, invalid) {
					http.Error(w, "replica changed", 409)
					return
				}
				data, e := json.Marshal(st)
				if e != nil {
					http.Error(w, e.Error(), 500)
					return
				}
				err = s.session.Record(ctx, v, data)
			case "/v1/worker/poll":
				// Policy is operator-owned. Persist the raw registration separately
				// from the effective settings used for this scheduling snapshot.
				sample := poll
				sample.Facts.Policy = nil
				sample.Facts.Ephemeral = true
				sample.Facts.Prepared = maps.Clone(poll.Facts.Prepared)
				if err = applyPoll(st, id, f, sample); err != nil {
					http.Error(w, err.Error(), 409)
					return
				}
				data, e := json.Marshal(st)
				if e != nil {
					http.Error(w, e.Error(), 500)
					return
				}
				info, e := json.Marshal(sample.Facts)
				if e != nil {
					http.Error(w, e.Error(), 500)
					return
				}
				err = s.session.RecordRemote(ctx, v, id, info, data)
			}
			if errors.Is(err, cluster.ErrConflict) {
				continue
			}
			if err != nil {
				http.Error(w, err.Error(), 503)
				return
			}
			if r.URL.Path == "/v1/worker/invalid" {
				respond(w, true)
			} else {
				// RecordRemote succeeded. Include proof even when scopedView
				// omits this job or exposes only its newer attempt.
				reply := scopedView(st, v, id, f, true)
				reply.Scratch = releasedScratch(st, id, poll.Scratch)
				respond(w, reply)
			}
			return
		}
		if err = s.session.UpdateNetwork(ctx, v); errors.Is(err, cluster.ErrConflict) {
			continue
		}
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		if r.URL.Path == "/v1/worker/leave" {
			respond(w, true)
			return
		}
	}
}

func markInvalid(st *control.State, node string, i invalidReplica) bool {
	v := st.Catalog.Versions[i.Input.Ref()]
	if v == nil || v.Input != i.Input || i.Reason == "" {
		return false
	}
	r, ok := v.Replicas[node]
	if !ok || r != i.Previous {
		return false
	}
	r.RecordCheck(i.Integrity, safeStorageText(i.Reason))
	v.Replicas[node] = r
	return true
}

func candidate(st *control.State, j *control.Job, id string, f control.Fleet) bool {
	if j == nil || j.Result != "" || j.Intent == control.Pause || j.Rejected[id] != "" {
		return false
	}
	if j.Started || j.Allocation != nil {
		return j.Latest() != nil && j.Latest().Node == id
	}
	set, err := st.GPUSet(j)
	return err == nil && f.Live(id) && st.WaitingFor(j, f.Live) == "" && f[id].Hardware.MatchesPlacement(j.Spec.Requires.Requirements, set) == nil
}

// Only transfers involving this node and its own replicas can be disclosed.
// A peer lookup may authorize reads, but must never deliver a new operation.
func storageView(st *control.State, v cluster.View, id, session string) remoteView {
	out := remoteView{Gateways: v.Network.Gateways(), Peers: map[string]cluster.Participant{}}
	// A storage read may fetch this host's own limit. Never send a
	// detached participant other nodes' policies or the control ledger.
	if session == "" {
		out.State.NodePolicies = map[string]control.NodePolicy{id: {StorageLimit: st.NodePolicies[id].StorageLimit}}
	}
	if op := st.Storage[id]; session != "" && op != nil && op.Result == nil && op.Session == session {
		out.Storage = op
	}
	c := &out.State.Catalog
	c.Versions = map[string]*control.Version{}
	c.Transfers = map[string]*control.Transfer{}
	for key, t := range st.Catalog.Transfers {
		if t.Done || t.Source != id && t.Target != id {
			continue
		}
		other := t.Source
		if other == id {
			other = t.Target
		}
		if _, ok := v.Active[other]; ok {
			out.Peers[other] = v.Network.Nodes[other]
		}
		copy := *t
		copy.Job = ""
		c.Transfers[key] = &copy
		ver := *st.Catalog.Versions[t.Ref]
		ver.Replicas = nil
		if rep, ok := st.Catalog.Versions[t.Ref].Replicas[id]; ok {
			ver.Replicas = map[string]control.Replica{id: rep}
		}
		c.Versions[t.Ref] = &ver
	}
	return out
}

// Omit unrelated jobs, request receipts, secrets in other commands, remote
// filesystem paths, and membership tickets. A preparation needs no script.
func scopedView(st *control.State, v cluster.View, id string, f control.Fleet, poll bool) remoteView {
	var session string
	if poll {
		session = f[id].Session
	}
	out := storageView(st, v, id, session)
	if poll {
		out.Labels = f[id].Hardware.Labels
		out.Policy = f[id].Policy
		out.Prepare = st.PreparationOrder(id, f)
		out.Publication = st.NextPublication(id)
	}
	// Only workers need their complete local inventory for preparation.
	c := &out.State.Catalog
	for k, ver := range st.Catalog.Versions {
		if rep, ok := ver.Replicas[id]; ok {
			copy := *ver
			copy.Replicas = map[string]control.Replica{id: rep}
			c.Versions[k] = &copy
		}
	}
	out.State.Jobs = map[string]*control.Job{}
	for key, j := range st.Jobs {
		a := j.Latest()
		own := a != nil && a.Node == id
		if !poll {
			if own && j.Result != "" && a.Released && j.Allocation == nil && a.Uncertain == "" && a.AllDone() {
				out.State.Jobs[key] = &control.Job{Started: true, Result: j.Result, Attempts: []*control.Attempt{{Node: id, Released: true}}}
			}
			continue
		}
		copy := *j
		copy.Rejected = nil
		copy.Problem = ""
		copy.Spec.Description = ""
		copy.Spec.Publish = nil
		copy.Publications = nil
		copy.Spec.Require, copy.Spec.When = nil, nil
		copy.Spec.Prefers = domain.Preference{}
		if own && (!a.Released || j.Started && j.Result == "") {
			copy.Attempts = []*control.Attempt{a}
			copy.Spec.Commands = authorizedScripts(j.Spec.Commands, a)
		} else {
			if !candidate(st, j, id, f) {
				continue
			}
			if _, _, err := st.Catalog.Resolve(j, id, false, nil); err != nil {
				continue
			}
			copy.Attempts = nil
			copy.Inputs = nil
			copy.Instance = ""
			copy.Spec.Commands = domain.Commands{Start: ":"}
			copy.Spec.Name = "prepare"
		}
		// Give workers only the local physical constraint, not a reference
		// to another job or its execution history.
		if copy.Spec.Requires.GPU.SameAs != "" {
			if set, err := st.GPUSet(j); err == nil && set != nil && set.Node == id {
				if out.GPUSets == nil {
					out.GPUSets = map[string]*scheduler.GPUSet{}
				}
				out.GPUSets[key] = set
			}
			copy.Spec.Requires.GPU.SameAs = ""
		}
		out.State.Jobs[key] = &copy
	}
	return out
}

// The local lifecycle needs to know whether a hook exists. Its contents
// become visible only when the scheduling leader has granted that command.
func authorizedScripts(c domain.Commands, a *control.Attempt) domain.Commands {
	scripts := map[string]*string{"start": &c.Start, "resume": &c.Resume, "interrupt": &c.Interrupt, "finalize": &c.Finalize, "on_failure": &c.OnFailure}
	for _, op := range a.Commands() {
		if op.Phase == control.Granted {
			delete(scripts, op.Kind)
		}
	}
	for _, script := range scripts {
		if *script != "" {
			*script = ":"
		}
	}
	return c
}

func applyPoll(st *control.State, id string, f control.Fleet, p workerPoll) error {
	n := p.Facts
	if n.Runtimes != nil && len(n.Runtimes) == 0 {
		return errors.New("empty runtime inventory")
	}
	for kind, r := range n.Runtimes {
		if !slices.Contains(runcheck.Names(), kind) ||
			r.Status != control.RuntimeAvailable && r.Status != control.RuntimeUnavailable && r.Status != control.RuntimeUnconfigured ||
			r.Backend != "" && !identity.ValidName(r.Backend) ||
			len(r.Reason) > 512 || safeStorageText(r.Reason) != r.Reason {
			return errors.New("invalid worker runtime status")
		}
	}
	n.Ephemeral = true
	if n.Hardware.ID != id || !identity.ValidName(n.Session) || n.Hardware.Allocations != nil {
		return errors.New("invalid worker identity or resource sample")
	}
	if old := f[id].Session; old != "" && old != n.Session {
		return errors.New("worker session still active")
	}
	if n.Hardware.Unavailable == "" {
		if _, err := scheduler.Schedule(scheduler.Snapshot{Nodes: []scheduler.Node{n.Hardware}}); err != nil {
			return err
		}
	}
	st.NodePolicies[id].ApplyTo(&n)
	f[id] = n
	p.storageReports.apply(st, id, n.Session)
	for key, ready := range n.Prepared {
		j := st.Jobs[key]
		if !candidate(st, j, id, f) {
			delete(n.Prepared, key)
			continue
		}
		if ready.Runtime != "" && !slices.Contains(runcheck.Names(), ready.Runtime) {
			return errors.New("invalid environment runtime")
		}
		if ready.Instance != "" && !identity.ValidName(ready.Instance) {
			return errors.New("invalid environment instance")
		}
		inputs, _, err := st.Catalog.Resolve(j, id, false, nil)
		if err != nil || !maps.Equal(inputs, ready.Inputs) && ready.Problem == "" {
			delete(n.Prepared, key)
		}
	}
	for _, r := range p.Evidence {
		if err := recordEvidence(st, id, n.Session, r); err != nil {
			return err
		}
	}
	return nil
}

func recordEvidence(st *control.State, id, session string, e attemptEvidence) error {
	j := st.Jobs[e.Job]
	if j == nil || j.Revision != e.Revision {
		return nil
	}
	a := j.Latest()
	if a == nil || a.ID != e.Attempt || a.Node != id || a.Settled() {
		return nil
	}
	for _, r := range e.Reports {
		if r.Attempt != a.ID || (r.Phase != control.Ready && r.Phase != control.Sealed && r.Phase != control.Running && r.Phase != control.Exited) {
			return errors.New("invalid execution observation")
		}
		if r.Phase == control.Ready {
			if r.Owner != session {
				return errors.New("ready report from different session")
			}
			for _, op := range a.Commands() {
				if op.ID == r.Command && op.Phase == control.Ready {
					op.Owner = session
				}
			}
		}
		if err := j.Observe(r); err != nil {
			return err
		}
	}
	if e.Uncertain != "" {
		a.Uncertain = e.Uncertain
	}
	if e.Released {
		if !a.AllDone() || (j.Result == "" && a.Interrupted == "" && a.Main.Phase != control.Sealed) || a.Uncertain != "" && !strings.HasPrefix(a.Uncertain, "release pending: ") {
			return errors.New("premature release")
		}
		a.Uncertain = ""
		a.Released = true
		st.Catalog.TouchInputs(a, time.Now().Unix())
	}
	return nil
}

// Keep one unacknowledged batch. Re-reading local execution records after a
// conflict or restart is safe; losing a response never grants permission.
func (s *server) workerTick(parent, ctx context.Context) error {
	var reply remoteView
	s.pending.Scratch = s.scratch.request()
	s.pending.Facts = s.facts
	s.pending.Facts.StorageOps = true
	if err := s.worker.Call(ctx, "", "/v1/worker/poll", s.pending, &reply); err != nil {
		return err
	}
	if reply.Retired {
		return cluster.ErrRetired
	}
	s.scratch.confirm(reply.Scratch)
	s.worker.RememberGateways(reply.Gateways)
	st := &reply.State
	s.remoteStorageTick(parent, reply)
	s.publicationTick(parent, reply.Publication)
	// Prepare against the same labels the gateway used to select candidates.
	// Do not feed overrides back into the worker's own hardware sample.
	effective := s.facts
	effective.Hardware.Labels = reply.Labels
	if reply.Policy != nil {
		reply.Policy.ApplyTo(&effective)
	}
	s.updateFacts(parent, st, control.Fleet{s.cfg.ID: effective}, reply.Prepare, reply.GPUSets)
	// Diff the local executor's evidence, never send a mutated Job or Spec.
	revisions := map[string]uint64{}
	before := map[string]control.Command{}
	wasUncertain := map[string]bool{}
	for id, j := range st.Jobs {
		if a := j.Latest(); a != nil && !a.Released {
			revisions[id] = j.Revision
			wasUncertain[id] = a.Uncertain != ""
			for _, c := range a.Commands() {
				before[c.ID] = *c
			}
		}
	}
	if err := s.executor.Step(st); err != nil {
		return err
	}
	for id, rev := range revisions {
		a := st.Jobs[id].Latest()
		e := attemptEvidence{Job: id, Attempt: a.ID, Revision: rev, Uncertain: a.Uncertain, Released: a.Released}
		for _, c := range a.Commands() {
			prior, ok := before[c.ID]
			if !ok || prior == *c && !(wasUncertain[id] && prior.Phase == control.Running && a.Uncertain == "") {
				continue
			}
			e.Reports = append(e.Reports, control.Report{Attempt: a.ID, Command: c.ID, Owner: c.Owner, Phase: c.Phase, Code: c.Code, Detail: c.Detail})
		}
		if e.Uncertain != "" || e.Released || len(e.Reports) != 0 {
			s.pending.Evidence = append(s.pending.Evidence, e)
		}
	}
	return nil
}
