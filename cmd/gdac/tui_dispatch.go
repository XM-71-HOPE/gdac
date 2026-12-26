package main

import (
	"fmt"
	"time"

	"gdac/internal/control"
)

const dispatchPeriod = time.Minute

type capacityShare struct{ used, total float64 }

func (s capacityShare) text() string {
	if s.total == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100*s.used/s.total)
}

type dispatchSample struct {
	at time.Time
	// GPUs, VRAM bytes, host RAM bytes. Counts and amounts are integrated
	// separately so one minute of a four-card fleet weighs four GPU-minutes.
	metrics [3]capacityShare
}

type dispatchWindow []dispatchSample

func (d *dashboard) observeDispatch(now time.Time) {
	point := dispatchSample{at: now}
	gpu, vram, ram := &point.metrics[0], &point.metrics[1], &point.metrics[2]
	cards := map[cardKey]bool{}
	ready := map[string]bool{}
	for id, facts := range d.view.Fleet {
		if _, state := d.nodeStatus(id); state != "ready" {
			continue
		}
		ready[id] = true
		ram.total += float64(facts.Hardware.RAM)
		for _, g := range facts.Hardware.GPUs {
			cards[cardKey{id, g.UUID}] = true
			gpu.total++
			vram.total += float64(g.VRAM)
		}
	}
	for _, j := range d.view.Jobs {
		a := j.Latest()
		if a == nil || j.Allocation == nil || !ready[a.Node] || a.Main.Phase != control.Running || a.Released || a.Uncertain != "" || j.Result != "" {
			continue
		}
		ram.used += float64(j.Allocation.RAM)
		for uuid, b := range j.Allocation.VRAM {
			key := cardKey{a.Node, uuid}
			if unused, ok := cards[key]; ok {
				if unused {
					gpu.used++
					cards[key] = false
				}
				vram.used += float64(b)
			}
		}
	}
	w := d.dispatch
	if len(w) > 0 {
		gap := now.Sub(w[len(w)-1].at)
		if gap <= 0 || gap > 4*time.Second {
			w = nil
		}
	}
	w = append(w, point)
	for len(w) > 1 && now.Sub(w[1].at) >= dispatchPeriod {
		w = w[1:]
	}
	d.dispatch = w
}

// Hold each observed state until the next successful poll. Only integrate
// complete intervals, clipping the oldest at the moving window boundary.
func (w dispatchWindow) average() (out [3]capacityShare, coverage time.Duration) {
	if len(w) < 2 {
		return
	}
	end := w[len(w)-1].at
	for i, p := range w[:len(w)-1] {
		dt := min(w[i+1].at.Sub(p.at), dispatchPeriod-end.Sub(w[i+1].at))
		if dt <= 0 {
			continue
		}
		coverage += dt
		for j, m := range p.metrics {
			out[j].used += m.used * dt.Seconds()
			out[j].total += m.total * dt.Seconds()
		}
	}
	return
}
