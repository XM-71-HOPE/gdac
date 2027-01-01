// Package runcheck probes local execution capabilities without preparing jobs.
package runcheck

import (
	"context"
	"maps"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/runtime"
)

func Backend(dir string, n config.Node) runtime.Backend {
	return runtime.Backend{
		Root: filepath.Join(dir, "work"), Node: n.ID,
		AllowUnsandboxed: n.AllowUnsandboxed, UnixFirst: n.UnixFirst, UnixLast: n.UnixLast, UnixReadGID: n.UnixReadGID,
	}
}

func Names() []string { return []string{"native", "venv", "docker"} }

type Report struct {
	Node     string                           `json:"node"`
	Runtimes map[string]control.RuntimeStatus `json:"runtimes"`
}

// Snapshot pairs the public inventory with the local evidence for pinned
// instances. Only the per-instance verdict goes to the control plane.
type Snapshot struct {
	Runtimes map[string]control.RuntimeStatus
	Bindings map[string]runtime.Availability
}

type probeFunc func(context.Context, string) (runtime.Availability, error)
type Monitor struct {
	node   string
	probe  probeFunc
	latest atomic.Pointer[Snapshot]
}

func New(b runtime.Backend) *Monitor {
	return &Monitor{node: b.Node, probe: b.ProbeAvailability}
}

// Each snapshot is immutable so a long probe cannot block heartbeats or race
// an in-flight preparation. A refresh of one runtime leaves its peers intact.
func (m *Monitor) Current() *Snapshot {
	if m == nil {
		return nil
	}
	return m.latest.Load()
}

func (m *Monitor) Snapshot() map[string]control.RuntimeStatus {
	if r := m.Current(); r != nil {
		return r.Runtimes
	}
	return nil
}

// Refresh is serialized by the local listener. Only probe the built-ins. A
// failed probe is a valid observation, not a failure of the check command.
func (m *Monitor) Refresh(ctx context.Context, target string) Report {
	names := Names()
	if target != "--all" {
		names = []string{target}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	rs := make([]control.RuntimeStatus, len(names))
	bindings := make([]runtime.Availability, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			backend, err := m.probe(ctx, name)
			if err != nil {
				rs[i] = control.RuntimeStatus{Status: control.RuntimeUnavailable, Reason: err.Error()}
			} else {
				rs[i] = control.RuntimeStatus{Status: control.RuntimeAvailable, Backend: backend.Preferred}
				bindings[i] = backend
			}
		})
	}
	wg.Wait()
	all := &Snapshot{Runtimes: make(map[string]control.RuntimeStatus), Bindings: make(map[string]runtime.Availability)}
	if prev := m.Current(); prev != nil {
		maps.Copy(all.Runtimes, prev.Runtimes)
		maps.Copy(all.Bindings, prev.Bindings)
	}
	result := Report{Node: m.node, Runtimes: make(map[string]control.RuntimeStatus)}
	for i, name := range names {
		result.Runtimes[name] = rs[i]
		all.Runtimes[name] = rs[i]
		all.Bindings[name] = bindings[i]
	}
	m.latest.Store(all)
	return result
}
