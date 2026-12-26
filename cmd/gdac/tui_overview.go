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
)

type cardKey struct{ node, uuid string }
type samples struct {
	at    int64
	trend []rune
}

// Keep a bounded, client-local history. A one-second UI poll can see the
// same hardware sample twice. Neither another poll nor a keystroke adds data.
func (d *dashboard) recordSamples(st api.Status) {
	next := map[cardKey]samples{}
	for id, facts := range st.Fleet {
		if facts.Hardware.Unavailable != "" || facts.SampledAt <= 0 {
			continue
		}
		for _, g := range facts.Hardware.GPUs {
			if g.Utilization == nil {
				continue
			}
			key := cardKey{id, g.UUID}
			s := d.history[key]
			if facts.SampledAt != s.at {
				if facts.SampledAt < s.at || facts.SampledAt-s.at > 6000 {
					s.trend = nil
				}
				s.at = facts.SampledAt
				const limit = 60
				level := min(100, max(0, *g.Utilization))
				s.trend = append(s.trend, []rune("·▁▂▃▄▅▆▇█")[(level*8+99)/100])
				s.trend = s.trend[max(0, len(s.trend)-limit):]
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

func (d *dashboard) bar(value, total domain.Bytes, width int, style string) string {
	if total <= 0 {
		return d.paint(dim, strings.Repeat("·", width))
	}
	ratio := min(1.0, max(0.0, float64(value)/float64(total)))
	if ratio >= .95 {
		style = coral
	} else if ratio >= .80 {
		style = amber
	}
	lit := int(ratio*float64(width) + .5)
	return d.paint(style, strings.Repeat("█", lit)) + d.paint(dim, strings.Repeat("░", width-lit))
}

// Header, global meters and per-device meters share the very same columns.
// Keep both values legible in a small terminal, adding a second meter when
// there is space for the scheduler preview.
func (d *dashboard) memoryRow(width int, label string, m memoryReading) string {
	peakSize := 0
	if width >= 76 {
		peakSize = (width - 42) / 2
	}
	size := width - 42 - peakSize
	narrow := width < narrowWidth
	if label == "" {
		if narrow {
			return d.paint(dim, mobileMemory(width, "GiB", "Used", "Total", "Peak"))
		}
		return d.paint(dim, cell("  MEMORY", 12)+cell("LIVE", size)+"  "+cell("USED", 9)+cell("TOTAL", 9)+cell("PLAN PEAK", 10+peakSize))
	}
	live, used, total, peak := "—", "—", "—", "—"
	if m.total > 0 {
		total = gib(m.total)
		if !m.noSample {
			used = gib(m.used)
			live = fmt.Sprintf("%.0f%%", 100*float64(m.used)/float64(m.total))
		}
		if !m.noPlan {
			peak = gib(m.peak)
		}
	}
	if narrow {
		if label == "GPU VRAM" {
			label = "VRAM"
		}
		if label == "Host RAM" {
			label = "RAM"
		}
		return mobileMemory(width, label, used, total, peak)
	}
	meter := func(size int, value domain.Bytes, missing bool, color string) string {
		limit := m.total
		if missing {
			limit = 0
		}
		return d.bar(value, limit, size, color)
	}
	return cell("  "+label, 12) + meter(size-5, m.used, m.noSample, green) + " " + cell(live, 4) + "  " +
		cell(used, 9) + cell(total, 9) + meter(peakSize, m.peak, m.noPlan, teal) + cell(" "+peak, 10)
}

// Portrait terminals trade the two long memory bars for three numeric
// columns. Keep the utilization meter and history on separate lines.
func mobileMemory(width int, label, used, total, peak string) string {
	n := (width - 6) / 3
	return cell(" "+label, 6) + cell(used, n) + cell(total, n) + cell(peak, width-6-2*n)
}

func (d *dashboard) cardRows(id string, i int, g domain.GPU, width int) []string {
	var util, scale domain.Bytes
	busy := "—"
	if g.Utilization != nil {
		util, scale, busy = domain.Bytes(*g.Utilization), 100, usage(g)
	}
	model := cmp.Or(g.Model, g.Name, g.UUID)
	spark := func(size int) string {
		trend := d.history[cardKey{id, g.UUID}].trend
		if width < narrowWidth && len(trend) == 0 {
			return d.paint(dim, cell("—", size))
		}
		trend = trend[max(0, len(trend)-size):]
		return d.paint(teal, strings.Repeat(" ", size-len(trend))+string(trend))
	}
	if width < narrowWidth {
		return []string{
			cell(fmt.Sprintf(" GPU %d", i+1), 8) + cell(model, width-8),
			" Busy   " + d.bar(util, scale, width-13, teal) + " " + cell(busy, 4),
			d.paint(dim, " Trend  ") + spark(width-8),
		}
	}
	modelWidth := min(32, width-35)
	busySize := 0
	gauge := ""
	if width >= 76 {
		busySize = min(28, (width-56)/2)
		gauge = d.bar(util, scale, busySize-2, teal) + "  "
	}
	history := spark(width - 24 - modelWidth - busySize)
	return []string{cell(fmt.Sprintf("  GPU %d", i+1), 12) + cell(model, modelWidth) +
		"  Busy  " + gauge + cell(busy, 4) + history}
}

func (d *dashboard) overview(width, height int) string {
	rows := []string{}
	line := func(style, text string) {
		rows = append(rows, d.paint(style, cell(text, width)))
	}
	var vram, ram memoryReading
	var ready, cards, running, queued int
	ids := d.nodeIDs()
	for _, id := range ids {
		facts := d.view.Fleet[id]
		n := facts.Hardware
		role, state := d.nodeStatus(id)
		plan, planned := d.view.Plan.Nodes[id]
		title := "  " + cell(id, 24) + "  " + cell(role, 10) + cell(state, 13)
		if width < narrowWidth {
			title = " " + cell(id, width-13) + " " + state
		}
		if width >= 69 && facts.SampledAt > 0 && role == "compute" {
			title += "Sample  " + time.UnixMilli(facts.SampledAt).Format("15:04:05")
		}
		titleStyle := teal
		if state == "offline" || state == "unavailable" {
			titleStyle = coral
		}
		line(titleStyle, title)
		if state != "ready" {
			switch {
			case state == "offline":
				line(dim, "  No active registration")
			case role == "entry":
				line(dim, "  Entry · API only")
			default:
				line(amber, "  "+n.Unavailable)
			}
			continue
		}
		ready++
		cards += len(n.GPUs)
		host := memoryReading{n.RAM, n.External.RAM, plan.Peak.RAM, n.External.VRAM == nil, !planned}
		ram.add(host)
		rows = append(rows, d.memoryRow(width, "Host RAM", host))
		for i, g := range n.GPUs {
			used, measured := n.External.VRAM[g.UUID]
			mem := memoryReading{g.VRAM, used, plan.Peak.VRAM[g.UUID], !measured, !planned}
			vram.add(mem)
			rows = append(rows, d.cardRows(id, i, g, width)...)
			rows = append(rows, d.memoryRow(width, "VRAM", mem))
		}
	}
	if len(ids) == 0 {
		line(dim, "  Waiting for registered nodes")
	}
	line(dim, "── Allocations "+strings.Repeat("─", width-15))
	nameSize := min(30, max(9, (width-34)*3/5))
	nodeSize := min(22, width-nameSize-34)
	claim := func(name, node, state, gpu, host string) string {
		if width < narrowWidth {
			return " " + cell(name, width-13) + " " + state
		}
		return "  " + cell(name, nameSize) + " " + cell(node, nodeSize) + " " + cell(state, 14) + cell(gpu, 8) + " " + host
	}
	line(dim, claim("JOB", "NODE", "STATE", "VRAM", "RAM"))
	active := 0
	for _, key := range slices.Sorted(maps.Keys(d.view.Jobs)) {
		j := d.view.Jobs[key]
		node, state, _ := jobLine(d.view, j)
		switch state {
		case "running":
			running++
		case "queued":
			queued++
		}
		if j.Allocation == nil {
			continue
		}
		active++
		var memory domain.Bytes
		for _, v := range j.Allocation.VRAM {
			memory += v
		}
		line(jobStyle(state), claim(j.Spec.Name, node, state, gib(memory), gib(j.Allocation.RAM)))
		if width < narrowWidth {
			line(dim, " "+cell(node, width-13)+" GPU "+gib(memory))
		}
	}
	if active == 0 {
		line(dim, "  No active allocations")
	}
	d.page = height - 9
	d.overviewTop = min(d.overviewTop, max(0, len(rows)-d.page))
	lines := d.heading(width, d.overviewTop+1, len(rows))
	fixed := func(style, text string) { lines = append(lines, d.paint(style, cell(text, width))) }
	stats := "  " + cell("Ready", 6) + cell(fmt.Sprint(ready), 6) + cell("GPUs", 6) + cell(fmt.Sprint(cards), 6) +
		cell("Running", 8) + cell(fmt.Sprint(running), 5) + cell("Queued", 7) + fmt.Sprint(queued)
	if width < narrowWidth {
		stats = " GPU " + cell(fmt.Sprint(cards), 4) + "Run " + cell(fmt.Sprint(running), 4) + "Q " + fmt.Sprint(queued)
	}
	if width >= 75 {
		stats = cell(stats, 52) + "All memory in GiB"
	}
	fixed(teal, stats)
	lines = append(lines, d.memoryRow(width, "", memoryReading{}), d.memoryRow(width, "GPU VRAM", vram), d.memoryRow(width, "Host RAM", ram))
	fixed(dim, strings.Repeat("─", width))
	lines = append(lines, rows[d.overviewTop:min(d.overviewTop+d.page, len(rows))]...)
	for len(lines) < height-2 {
		fixed("", "")
	}
	if width < narrowWidth {
		fixed(dim, " — no data · Peak=plan")
		fixed("", " jk move  o back q quit")
	} else {
		fixed(dim, "  GiB  ·  — no data  ·  peak = scheduler preview")
		fixed("", "  ↑↓ scroll  PgUp/Dn  o back  Tab view  q quit")
	}
	return strings.Join(lines, "\r\n")
}
