package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/domain"
	"github.com/rivo/uniseg"
)

type cardKey struct{ node, uuid string }
type samples struct {
	at      int64
	planned bool
	levels  []int
}

func percent(value, total domain.Bytes) int {
	if total <= 0 {
		return 0
	}
	return min(100, max(0, int(100*float64(value)/float64(total)+.5)))
}

// One point per hardware snapshot. A simulated card has no utilization
// counter. It can show the scheduler's VRAM forecast on a separate scale.
func (d *dashboard) recordSamples(st api.Status) {
	next := map[cardKey]samples{}
	for id, facts := range st.Fleet {
		if st.Health[id].Readiness != "ready" || facts.Hardware.Unavailable != "" || facts.SampledAt <= 0 {
			continue
		}
		for _, g := range facts.Hardware.GPUs {
			level := 0
			planned := g.Model == "simulated"
			if planned {
				plan, ok := st.Plan.Nodes[id]
				if !ok || g.VRAM <= 0 {
					continue
				}
				level = percent(plan.Peak.VRAM[g.UUID], g.VRAM)
			} else if g.Utilization != nil {
				level = min(100, max(0, *g.Utilization))
			} else {
				continue
			}
			key := cardKey{id, g.UUID}
			s := d.history[key]
			if s.planned != planned || facts.SampledAt < s.at || facts.SampledAt-s.at > 6000 {
				s = samples{planned: planned}
			}
			if s.at != facts.SampledAt {
				s.at = facts.SampledAt
				s.levels = append(s.levels, level)
				s.levels = s.levels[max(0, len(s.levels)-60):]
			}
			next[key] = s
		}
	}
	d.history = next
}

// A missing observation is different from an idle card. Suppress an
// aggregate if even one of its contributing readings is absent.
type memoryReading struct {
	total, used, peak domain.Bytes
	noSample, noPlan  bool
}

func (m *memoryReading) add(v memoryReading) {
	m.total += v.total
	m.used += v.used
	m.peak += v.peak
	m.noSample = m.noSample || v.noSample
	m.noPlan = m.noPlan || v.noPlan
}

func gib(b domain.Bytes) string {
	if b > 0 && b < domain.GiB/10 {
		return "<0.1"
	}
	return fmt.Sprintf("%.1f", float64(b)/float64(domain.GiB))
}

func (m memoryReading) values() (string, string, string) {
	used, total, peak := "—", "—", "—"
	if m.total > 0 {
		total = gib(m.total)
		if !m.noSample {
			used = gib(m.used)
		}
		if !m.noPlan {
			peak = gib(m.peak)
		}
	}
	return used, total, peak
}

type nodeReading struct {
	id, role, state, sample, reason string
	host                            memoryReading
	count                           int
}

type cardReading struct {
	node, model, sample string
	number              int
	memory              memoryReading
	busy                string
	history             samples
}

type claimReading struct {
	name, node, state, progress string
	cards                       int
	vram, ram                   domain.Bytes
}

type fleetSummary struct {
	online, unconfirmed    int
	nodes                  []nodeReading
	cards                  []cardReading
	claims                 []claimReading
	vram, ram              memoryReading
	ready, running, queued int
}

// Both layouts use the same readings. Entry and offline nodes appear in
// the roster but do not contribute capacity or synthetic zero readings.
func (d *dashboard) fleetCapacity() fleetSummary {
	var fleet fleetSummary
	for _, id := range d.nodeIDs() {
		facts := d.view.Fleet[id]
		n := facts.Hardware
		role, state := d.nodeStatus(id)
		item := nodeReading{id: id, role: role, state: state, reason: d.nodeReason(id)}
		switch nodeHealth(d.view, id).Presence {
		case "online":
			fleet.online++
		case "unconfirmed":
			fleet.unconfirmed++
		}
		if state == "ready" {
			fleet.ready++
			if facts.SampledAt > 0 {
				item.sample = time.UnixMilli(facts.SampledAt).Format("15:04:05")
			}
			plan, ok := d.view.Plan.Nodes[id]
			item.count = len(n.GPUs)
			item.host = memoryReading{n.RAM, n.External.RAM, plan.Peak.RAM, n.External.VRAM == nil, !ok}
			fleet.ram.add(item.host)
			for i, g := range n.GPUs {
				used, measured := n.External.VRAM[g.UUID]
				mem := memoryReading{g.VRAM, used, plan.Peak.VRAM[g.UUID], !measured, !ok}
				fleet.vram.add(mem)
				busy := "—"
				if g.Utilization != nil {
					busy = usage(g)
				}
				fleet.cards = append(fleet.cards, cardReading{
					node: id, model: cmp.Or(g.Model, g.Name, g.UUID), number: i,
					sample: item.sample, memory: mem, busy: busy, history: d.history[cardKey{id, g.UUID}],
				})
			}
		}
		fleet.nodes = append(fleet.nodes, item)
	}
	return fleet
}

func (d *dashboard) fleetSummary() fleetSummary {
	fleet := d.fleetCapacity()
	for _, key := range slices.Sorted(maps.Keys(d.view.Jobs)) {
		j := d.view.Jobs[key]
		node, state, _ := jobLine(d.view, j)
		switch state {
		case "running":
			fleet.running++
		case "queued":
			fleet.queued++
		}
		if j.Allocation == nil {
			continue
		}
		var vram domain.Bytes
		for _, v := range j.Allocation.VRAM {
			vram += v
		}
		fleet.claims = append(fleet.claims, claimReading{j.Spec.Name, node, state, progress(d.view, j), len(j.Allocation.VRAM), vram, j.Allocation.RAM})
	}
	return fleet
}

func (d *dashboard) overview(width, height int) []string {
	fleet := d.fleetSummary()
	lines := d.heading(width, 0, 0)
	d.panels.tiled = width >= 77 && height >= 20
	if d.panels.tiled {
		lines = append(lines, d.fleetPanels(width, fleet)...)
		lines = append(lines, d.devicePanels(width, height-len(lines)-1, fleet)...)
		return append(lines, d.panelKeys(width))
	}
	head, body := d.compactResources(width, fleet)
	lines = append(lines, head...)
	d.page = height - len(lines) - 1
	last := max(0, len(body)-d.page)
	d.overviewTop = min(d.overviewTop, last)
	lines = append(lines, body[d.overviewTop:min(d.overviewTop+d.page, len(body))]...)
	for len(lines) < height-1 {
		lines = append(lines, strings.Repeat(" ", width))
	}
	keys := " jk move  o back q quit"
	if width >= narrowWidth {
		keys = "  ↑↓ scroll  PgUp/Dn  o back   Tab view   q quit"
	}
	keys += d.commandKey(width, uniseg.StringWidth(keys))
	if width >= 77 && last > 0 {
		note := fmt.Sprintf("%d–%d / %d", d.overviewTop+1, d.overviewTop+d.page, len(body))
		keys = cell(keys, width-25) + rightCell(note, 23) + "  "
	}
	lines = append(lines, d.paint(dim, cell(keys, width)))
	return lines
}

// Short windows and portrait terminals keep a pinned numeric summary and
// stack the remaining sections in a single scrollable column.
func (d *dashboard) compactResources(w int, f fleetSummary) ([]string, []string) {
	var rows []string
	line := func(style, text string) { rows = append(rows, d.paint(style, cell(text, w))) }
	memory := func(label, used, total, peak string) string {
		col := min(11, (w-5)/3)
		return cell(" "+label, w-3*col) + rightCell(used, col) + rightCell(total, col) + rightCell(peak, col)
	}
	addMemory := func(label string, m memoryReading) {
		u, t, p := m.values()
		line("", memory(label, u, t, p))
	}
	line(teal, " GPU "+cell(fmt.Sprint(len(f.cards)), 4)+"Run "+cell(fmt.Sprint(f.running), 4)+"Q "+fmt.Sprint(f.queued))
	line(columnHead, memory("GiB", "Used", "Total", "Peak"))
	addMemory("VRAM", f.vram)
	addMemory("RAM", f.ram)
	line(edge, strings.Repeat("─", w))
	head := rows
	rows = nil
	section := func(title string) {
		title = strings.TrimRight(cell(title, w-4), " ")
		line(teal, "─ "+title+" "+strings.Repeat("─", w-3-uniseg.StringWidth(title)))
	}
	stateRow := func(name, state string) string { return " " + cell(name, w-13) + " " + state }
	dispatch := func() {
		metrics, span := d.dispatch.average()
		section(fmt.Sprintf("Dispatch · %ds", int(span.Seconds())))
		for i, name := range []string{"GPU time", "VRAM", "Host RAM"} {
			m := metrics[i]
			rows = append(rows, cell(" "+name, 10)+d.meter(m, w-18, teal)+rightCell(m.text(), 8))
		}
	}
	if len(f.cards) > 1 {
		dispatch()
	}
	for _, c := range f.cards {
		section(fmt.Sprintf("%s / GPU %d", c.node, c.number))
		line("", " "+c.model)
		line("", cell(" Busy", w-6)+rightCell(c.busy, 6))
		graph := "Trend"
		if c.model == "simulated" {
			graph = "Plan %"
		}
		line(blue, cell(" "+graph, 8)+rightCell(c.history.spark(w-8), w-8))
		addMemory("VRAM", c.memory)
	}
	if len(f.cards) <= 1 {
		dispatch()
	}
	summary := fmt.Sprintf("Nodes · %d ready", f.ready)
	if w >= 36 {
		summary += fmt.Sprintf(" · %d/%d online", f.online, len(f.nodes))
	}
	section(summary)
	for _, n := range f.nodes {
		line(jobStyle(n.state), stateRow(n.id, n.state))
		if n.state == "ready" {
			addMemory("RAM", n.host)
		} else if n.role == "entry" {
			line(dim, " Entry · Relay + packages")
		}
		if n.reason != "" {
			line(amber, " "+n.reason)
		}
	}
	section("Allocations")
	for _, c := range f.claims {
		line(jobStyle(c.state), stateRow(c.name, c.state))
		line(dim, " "+c.node)
		line("", cell(" VRAM", 6)+rightCell(gib(c.vram), w-10)+" GiB")
		line("", cell(" RAM", 6)+rightCell(gib(c.ram), w-10)+" GiB")
	}
	if len(f.claims) == 0 {
		line(dim, " No active allocations")
	}
	return head, rows
}

func (s samples) spark(width int) string {
	if len(s.levels) == 0 {
		return "—"
	}
	var b strings.Builder
	for _, v := range s.levels[max(0, len(s.levels)-width):] {
		b.WriteRune([]rune("·▁▂▃▄▅▆▇█")[(v*8+99)/100])
	}
	return b.String()
}
