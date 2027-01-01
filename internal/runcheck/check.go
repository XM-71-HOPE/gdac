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

type probeFunc func(context.Context, string) (string, error)
type Monitor struct {
	node   string
	probe  probeFunc
	latest atomic.Pointer[Report]
}

func New(b runtime.Backend) *Monitor {
	return &Monitor{node: b.Node, probe: b.Probe}
}

// Each snapshot is immutable so a long probe cannot block heartbeats or race
// an in-flight preparation. A refresh of one runtime leaves its peers intact.
func (m *Monitor) Snapshot() map[string]control.RuntimeStatus {
	if m != nil {
		if r := m.latest.Load(); r != nil {
			return r.Runtimes
		}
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
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			backend, err := m.probe(ctx, name)
			if err != nil {
				rs[i] = control.RuntimeStatus{Status: control.RuntimeUnavailable, Reason: err.Error()}
			} else {
				rs[i] = control.RuntimeStatus{Status: control.RuntimeAvailable, Backend: backend}
			}
		})
	}
	wg.Wait()
	all := maps.Clone(m.Snapshot())
	if all == nil {
		all = make(map[string]control.RuntimeStatus)
	}
	result := Report{Node: m.node, Runtimes: make(map[string]control.RuntimeStatus)}
	for i, name := range names {
		result.Runtimes[name] = rs[i]
		all[name] = rs[i]
	}
	m.latest.Store(&Report{Node: m.node, Runtimes: all})
	return result
}
