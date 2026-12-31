package control

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"gdac/internal/diagnostic"
	"gdac/internal/domain"
)

// Identity is independent of scheduling order and the (reusable) display name.
func (s *State) newID() string {
	for {
		var nonce [16]byte
		rand.Read(nonce[:])
		id := hex.EncodeToString(nonce[:])
		if s.Jobs[id] == nil {
			return id
		}
	}
}

// ResolveJob also understands pre-upgrade job-N IDs. Never guess between
// a name and another job's prefix, even if one of the jobs has closed.
func ResolveJob(jobs map[string]*Job, ref string) (*Job, error) {
	if j := jobs[ref]; j != nil {
		return j, nil
	}
	nameOnly := strings.HasPrefix(ref, "@")
	idOnly := strings.HasPrefix(ref, "#")
	key := ref
	if nameOnly || idOnly {
		key = ref[1:]
	}
	var found *Job
	for id, j := range jobs {
		byName := !idOnly && j.Result == "" && j.Spec.Name == key
		byID := !nameOnly && (id == key || len(id) == 32 && strings.HasPrefix(id, key))
		if key != "" && (byName || byID) {
			if found != nil {
				return nil, diagnostic.Errorf("ambiguous_reference", "ambiguous job %q, use a full ID, '#prefix' or @name", ref)
			}
			found = j
		}
	}
	if found == nil {
		return nil, diagnostic.Errorf("not_found", "unknown job %q, use the ID for a closed job", ref)
	}
	return found, nil
}

func (s *State) availableName(name, except string) error {
	if !domain.ValidJobName(name) {
		return fmt.Errorf("invalid job name %q", name)
	}
	for id, j := range s.Jobs {
		if name == id || (id != except && j.Result == "" && j.Spec.Name == name) {
			return diagnostic.Errorf("name_conflict", "job name %q already in use by %s", name, id)
		}
	}
	return nil
}

// Bind on the submission copy, after receipt lookup. Only an unqualified
// self is reserved. An explicit @self always names an existing job.
func (s *State) bindGPU(spec *domain.Spec) error {
	g := &spec.Requires.GPU
	ref := g.SameAs
	if ref == "" || ref == "self" {
		return nil
	}
	if ref == spec.Name {
		// A name matching another job's ID prefix must not silently bind
		// to either job. The caller can use self or an explicit #prefix.
		for id := range s.Jobs {
			if len(id) == 32 && strings.HasPrefix(id, ref) {
				return diagnostic.Errorf("ambiguous_reference", "ambiguous same_as %q, use self or '#prefix'", ref)
			}
		}
		g.SameAs = "self"
		return nil
	}
	other, err := ResolveJob(s.Jobs, ref)
	if err != nil {
		return fmt.Errorf("same_as: %w", err)
	}
	if other.Spec.Requires.GPU.IsZero() {
		return diagnostic.Errorf("invalid_spec", "same_as cannot reference CPU-only job %s", other.ID)
	}
	g.SameAs = other.ID
	return nil
}

// Bind aliases on a copy. The original request remains available for receipt
// comparison after a lost reply or a concurrent change of ownership.
func (s *State) bind(src []string) ([]string, error) {
	rules := slices.Clone(src)
	for i, rule := range rules {
		ref, event := domain.Dependency(rule)
		j, err := ResolveJob(s.Jobs, ref)
		if err != nil {
			return nil, fmt.Errorf("dependency %q: %w", rule, err)
		}
		rules[i] = j.ID + ":" + event
	}
	return rules, nil
}
