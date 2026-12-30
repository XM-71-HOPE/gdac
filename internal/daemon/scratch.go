package daemon

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"gdac/internal/control"
	"gdac/internal/identity"
	"gdac/internal/runtime"
)

// A poll normally omits closed jobs and superseded attempts. Only answer
// bounded, node-local lookups against a committed snapshot. The durable
// assignment, not the latest instance or a worker-supplied path, is binding.
const scratchBatchSize = 64

func releasedScratch(st *control.State, node string, ids []string) map[string]runtime.ScratchOwner {
	if len(ids) > scratchBatchSize {
		return nil
	}
	var owners map[string]runtime.ScratchOwner
	for _, id := range ids {
		cut := strings.LastIndex(id, "-a")
		if cut <= 0 || !identity.ValidName(id) {
			continue
		}
		j := st.Jobs[id[:cut]]
		n, err := strconv.Atoi(id[cut+2:])
		if err != nil || j == nil || j.ID != id[:cut] || n <= 0 || n > len(j.Attempts) {
			continue
		}
		a := j.Attempts[n-1]
		if a == nil || a.Node != node || a.ID != id || !identity.ValidName(a.Instance) {
			continue
		}
		if !a.Released || a.Forgotten || a.Uncertain != "" || slices.Contains(a.Stops, nil) || !a.AllDone() {
			continue
		}
		// A sealed launch might never close its job. Successful interruptions
		// also release the attempt while leaving the job resumable.
		if j.Result == "" && a.Interrupted != "pause" && a.Interrupted != "preempt" && a.Main.Phase != control.Sealed {
			continue
		}
		if owners == nil {
			owners = make(map[string]runtime.ScratchOwner)
		}
		owners[id] = runtime.ScratchOwner{Job: j.ID, Node: node, Attempt: id, Instance: a.Instance}
	}
	return owners
}

// One background consumer per live registration. The tick loop only
// handles small immutable ID batches, never filesystem traversal or removal.
type scratchQueue struct {
	ask     chan []string
	answer  chan map[string]runtime.ScratchOwner
	waiting []string // tick loop only, retained across failed worker polls
}

func (q *scratchQueue) request() []string {
	if q.waiting == nil {
		select {
		case q.waiting = <-q.ask:
		default:
		}
	}
	return q.waiting
}

func (q *scratchQueue) confirm(released map[string]runtime.ScratchOwner) {
	if q.waiting != nil {
		q.answer <- released
		q.waiting = nil
	}
}

func (q *scratchQueue) start(parent context.Context, b runtime.Backend) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	q.ask = make(chan []string, 1)
	q.answer = make(chan map[string]runtime.ScratchOwner, 1)
	go func() {
		defer close(done)
		q.run(ctx, b)
	}()
	return func() { cancel(); <-done }
}

type scratchRetry struct {
	after time.Time
	delay time.Duration
}

func (r scratchRetry) failed(now time.Time) scratchRetry {
	r.delay = min(time.Minute, max(time.Second, 2*r.delay))
	r.after = now.Add(r.delay)
	return r
}

func (q *scratchQueue) run(ctx context.Context, b runtime.Backend) {
	failures := map[string]scratchRetry{}
	var scan scratchRetry
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		ids, err := b.PendingScratch()
		if err != nil {
			scan = scan.failed(time.Now())
			log.Printf("node %s: scratch index unavailable: %v (retry in %s)", b.Node, err, scan.delay)
			timer.Reset(scan.delay)
			continue
		}
		scan = scratchRetry{}
		now := time.Now()
		ids = slices.DeleteFunc(ids, func(id string) bool { return now.Before(failures[id].after) })
		for batch := range slices.Chunk(ids, scratchBatchSize) {
			select {
			case <-ctx.Done():
				return
			case q.ask <- batch:
			}
			var released map[string]runtime.ScratchOwner
			select {
			case <-ctx.Done():
				return
			case released = <-q.answer:
			}
			for _, id := range batch {
				owner, ok := released[id]
				if !ok || owner.Attempt != id || owner.Node != b.Node {
					continue
				}
				if ctx.Err() != nil {
					return
				}
				if err := b.CleanScratch(ctx, owner); err != nil {
					if ctx.Err() != nil {
						return
					}
					failures[id] = failures[id].failed(time.Now())
					log.Printf("node %s: scratch cleanup for job %s attempt %s: %v (retry in %s)", b.Node, owner.Job, id, err, failures[id].delay)
				} else {
					delete(failures, id)
				}
			}
		}
		timer.Reset(time.Second)
	}
}
