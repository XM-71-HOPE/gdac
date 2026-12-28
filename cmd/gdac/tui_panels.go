package main

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"
)

// The panel summary shares the start of the second column with the table.
const (
	firstColumn  = 14
	stateColumn  = 12
	countColumn  = 6
	memoryColumn = 8
	peakColumn   = 11
	// Put the rule ticks inside the gaps between column groups.
	groupGap  = "    "
	tickInset = len(groupGap) / 2
)

// A group spans the numeric columns between two ticks on the top rule.
// Its left edge is relative to the panel, not to the terminal.
type memoryGroup struct{ start, width int }

// A panel adds two border cells and two gutters to a pre-aligned table.
func (d *dashboard) panel(w int, title, note string, rows []string, group memoryGroup) []string {
	end := w - 1
	if group.width > 0 {
		end = group.start
	}
	titleWidth := end - 4
	if note != "" {
		titleWidth = firstColumn - 2
	}
	title = strings.TrimRight(cell(title, titleWidth), " ")
	top := d.paint(edge, "╭ ") + d.paint(bright, title)
	pos := 2 + uniseg.StringWidth(title)
	if note != "" {
		top += d.paint(edge, " "+strings.Repeat("─", firstColumn-pos)+" ")
		note = strings.TrimRight(cell(note, end-firstColumn-4), " ")
		top += d.paint(dim, note)
		pos = 2 + firstColumn + uniseg.StringWidth(note)
	}
	top += d.paint(edge, " "+strings.Repeat("─", end-pos-1))
	if group.width > 0 {
		left := (group.width - 6) / 2
		right := group.width - 6 - left
		top += d.paint(edge, "┬"+strings.Repeat("─", left)) + d.paint(dim, " GiB ") +
			d.paint(edge, strings.Repeat("─", right)+"┬"+strings.Repeat("─", w-2-end-group.width))
	}
	top += d.paint(edge, "╮")
	out := []string{top}
	bar := d.paint(edge, "│")
	for _, row := range rows {
		out = append(out, bar+" "+row+" "+bar)
	}
	return append(out, d.paint(edge, "╰"+strings.Repeat("─", w-2)+"╯"))
}

func (d *dashboard) meter(share capacityShare, size int, color string) string {
	if share.total <= 0 {
		return strings.Repeat(" ", size)
	}
	n := min(size, max(0, int(share.used/share.total*float64(size)+.5)))
	return d.paint(color, strings.Repeat("━", n)) + d.paint(edge, strings.Repeat("─", size-n))
}

func (d *dashboard) dispatchPanel(w int) []string {
	metrics, coverage := d.dispatch.average()
	note := fmt.Sprintf("%ds avg", int(coverage.Seconds()))
	if coverage == 0 {
		note = "sampling"
	}
	rows := []string{}
	for i, name := range []string{"GPU time", "VRAM", "Host RAM"} {
		m := metrics[i]
		color := []string{teal, blue, green}[i]
		rows = append(rows, cell(name, 10)+d.meter(m, w-22, color)+d.paint(color, rightCell(m.text(), 8)))
	}
	return d.panel(w, "Dispatch", note, rows, memoryGroup{})
}

func (m memoryReading) livePercent() string {
	if m.noSample || m.total <= 0 {
		return "—"
	}
	return fmt.Sprintf("%d%%", percent(m.used, m.total))
}

func (d *dashboard) fleetPanels(width int, f fleetSummary) []string {
	grid := tableColumns(width)
	left := grid.dispatchWidth()
	right := width - left - 1
	rows := d.dispatchPanel(left)
	// Every numeric header and value shares the same right edge.
	track := grid.tail
	labelSize := right - 4 - 2*memoryColumn - peakColumn - track
	showLive := track >= 8
	if showLive {
		track -= 8
	}
	memory := func(label, used, total, live, peak, bar string) string {
		row := cell(label, labelSize) + memoryCells(used, total, peak)
		if showLive {
			row += rightCell(live, 8)
		}
		return row + bar
	}
	title := ""
	if track >= 14 {
		title = "  PLAN / TOTAL"
	}
	metrics := []string{d.paint(columnHead, memory("RESOURCE", "USED", "TOTAL", "LIVE", "PLAN PEAK", cell(title, track)))}
	for i, m := range []memoryReading{f.vram, f.ram} {
		used, total, peak := m.values()
		share := capacityShare{float64(m.peak), float64(m.total)}
		if m.noPlan {
			share = capacityShare{}
		}
		bar := strings.Repeat(" ", track)
		if track >= 14 {
			bar = "  " + d.meter(share, track-10, blue) + rightCell(share.text(), 8)
		}
		metrics = append(metrics, memory([]string{"GPU VRAM", "Host RAM"}[i], used, total, m.livePercent(), peak, bar))
	}
	other := d.panel(right, "Memory", "", metrics, grid.memoryGroup(right))
	for i := range rows {
		rows[i] += " " + other[i]
	}
	return rows
}

// Render a fixed 0–100% scale. One column represents one observation, with
// the most recent on the right. No samples are synthesized to fill a plot.
func (d *dashboard) plot(s samples, width, height int) []string {
	levels := s.levels[max(0, len(s.levels)-(width-6)):]
	color := teal
	if s.planned {
		color = blue
	}
	const steps = " ▁▂▃▄▅▆▇█"
	out := make([]string, height)
	for y := 0; y < height; y++ {
		label, grid := "", " "
		switch y {
		case 0:
			label, grid = "100", "·"
		case height - 1:
			label, grid = "0", "─"
		case height / 2:
			label, grid = "50", "·"
		}
		var row strings.Builder
		row.WriteString(d.paint(dim, rightCell(label, 4)+" "))
		row.WriteString(d.paint(edge, "│"+strings.Repeat(grid, width-6-len(levels))))
		lastStyle := ""
		var run strings.Builder
		for _, v := range levels {
			level := min(8, max(0, (v*height*8+50)/100-8*(height-y-1)))
			style, glyph := edge, grid
			if level > 0 {
				style, glyph = color, string([]rune(steps)[level])
			} else if y == height-1 {
				style, glyph = color, "━"
			}
			if style != lastStyle {
				if run.Len() > 0 {
					row.WriteString(d.paint(lastStyle, run.String()))
					run.Reset()
				}
				lastStyle = style
			}
			run.WriteString(glyph)
		}
		row.WriteString(d.paint(lastStyle, run.String()))
		out[y] = row.String()
	}
	return out
}

func (d *dashboard) gpuPanel(width, height int, c cardReading) []string {
	left := tableColumns(width).dispatchWidth() - 3
	right := width - 4 - left - 3
	metric := "GPU utilization"
	if c.model == "simulated" {
		metric = "Planned VRAM"
	}
	used, total, peak := c.memory.values()
	unit := func(value string) string {
		if value == "—" {
			return value
		}
		return value + " GiB"
	}
	field := func(label, val, style string) string {
		return d.paint(dim, cell(label, 13)) + d.paint(style, rightCell(val, left-13))
	}
	data := []string{
		d.paint(teal, cell(c.model, left)),
		field("Utilization", c.busy, teal),
		field("VRAM used", unit(used), ""),
		field("Plan peak", unit(peak), blue),
		field("Capacity", unit(total), bright),
		field("Sample", c.sample, ""),
	}
	for len(data) < height-2 {
		data = append(data, strings.Repeat(" ", left))
	}
	plot := d.plot(c.history, right, len(data)-1)
	end := "now"
	if len(c.history.levels) == 0 {
		end = "no data"
	}
	title := cell(" "+metric+" (%)", right-8) + rightCell(end, 8)
	rows := []string{}
	for i, row := range data {
		row += d.paint(edge, " │ ")
		if i == 0 {
			row += d.paint(columnHead, title)
		} else {
			row += plot[i-1]
		}
		rows = append(rows, row)
	}
	return d.panel(width, fmt.Sprintf("%s  /  GPU %d", c.node, c.number), "", rows, memoryGroup{})
}

// GPU and node rows share the same memory columns. The two label
// columns also fix the position of STATE in the allocation table.
type tableGrid struct {
	second, tail int
}

func tableColumns(w int) tableGrid {
	// Keep at least six columns for the history even in a 78-column window.
	remaining := w - 4 - firstColumn - stateColumn - countColumn - 2*memoryColumn - peakColumn
	second := min(12, remaining-6)
	return tableGrid{second, remaining - second}
}

func (g tableGrid) memoryGroup(w int) memoryGroup {
	width := 2*memoryColumn + peakColumn
	// On either side of the labels, keep one clear cell inside each tick.
	// An even distance between ticks centers the three letters of GiB.
	return memoryGroup{w - 2 - g.tail - width + tickInset, width - 1}
}

func (g tableGrid) dispatchWidth() int {
	// Allow 11 cells for RESOURCE and one for the gap between panels.
	return firstColumn + g.second + stateColumn + countColumn - 12
}

func memoryCells(used, total, peak string) string {
	return rightCell(used, memoryColumn) + rightCell(total, memoryColumn) + rightCell(peak, peakColumn)
}

func (d *dashboard) nodeMeter(size int, m memoryReading) string {
	if m.noSample || m.total == 0 {
		return rightCell("—", size)
	}
	share := capacityShare{float64(m.used), float64(m.total)}
	return groupGap + d.meter(share, size-len(groupGap)-8, green) + rightCell(share.text(), 8)
}

func (d *dashboard) nodePanel(w int, f fleetSummary, v tableWindow) []string {
	inner := w - 4
	grid := tableColumns(w)
	timeWidth := 0
	if grid.tail >= 10 {
		timeWidth = 10
	}
	meterWidth := grid.tail - timeWidth
	row := func(id, role, state, gpus, used, total, peak, meter, sample string) string {
		return cell(id, firstColumn-1) + " " + cell(role, grid.second) + cell(state, stateColumn) + rightCell(gpus, countColumn) + memoryCells(used, total, peak) + meter + rightCell(sample, timeWidth)
	}
	metric := ""
	if meterWidth >= 14 {
		metric = groupGap + "RAM LOAD"
	} else if meterWidth >= 8 {
		metric = rightCell("RAM %", meterWidth)
	}
	rows := []string{d.paint(columnHead, row("NODE", "ROLE", "STATE", "GPUs", "RAM", "TOTAL", "PLAN PEAK", cell(metric, meterWidth), "SAMPLE"))}
	for _, n := range f.nodes[v.top:v.end()] {
		if n.reason != "" {
			prefix := cell(n.id, firstColumn-1) + " " + cell(n.role, grid.second) + cell(n.state, stateColumn)
			rows = append(rows, prefix+d.paint(amber, cell("  "+n.reason, inner-firstColumn-grid.second-stateColumn)))
			continue
		}
		used, total, peak := n.host.values()
		count, sample := "—", "—"
		if n.state == "ready" {
			count, sample = fmt.Sprint(n.count), n.sample
		}
		meter := strings.Repeat(" ", meterWidth)
		if meterWidth >= 14 {
			meter = d.nodeMeter(meterWidth, n.host)
		} else if meterWidth >= 8 {
			meter = rightCell(n.host.livePercent(), meterWidth)
		}
		rows = append(rows, row(n.id, n.role, n.state, count, used, total, peak, meter, sample))
	}
	if len(f.nodes) == 0 {
		rows = append(rows, d.paint(dim, cell("Waiting for registered nodes", inner)))
	}
	return d.tablePanel(w, "Nodes", fmt.Sprintf("%d ready   %d/%d online", f.ready, f.online, len(f.nodes)), rows, grid.memoryGroup(w), v)
}

func (d *dashboard) allocationPanel(w int, f fleetSummary, v tableWindow) []string {
	inner := w - 4
	g := tableColumns(w)
	row := func(name, host, state, gpus, vram, ram, step string) string {
		return cell(name, firstColumn-1) + " " + cell(host, g.second-1) + " " + cell(state, stateColumn) + rightCell(gpus, countColumn) + rightCell(vram, memoryColumn) + rightCell(ram, memoryColumn) + groupGap + cell(step, g.tail+peakColumn-len(groupGap))
	}
	rows := []string{d.paint(columnHead, row("JOB", "NODE", "STATE", "GPUs", "VRAM", "RAM", "PROGRESS"))}
	for _, c := range f.claims[v.top:v.end()] {
		rows = append(rows, row(c.name, c.node, c.state, fmt.Sprint(c.cards), gib(c.vram), gib(c.ram), c.progress))
	}
	if len(f.claims) == 0 {
		rows = append(rows, d.paint(dim, centered("No active allocations", inner)))
	}
	group := g.memoryGroup(w)
	group.width = 2 * memoryColumn // Only VRAM and RAM belong to this group.
	return d.tablePanel(w, "Allocations", fmt.Sprintf("%d running   %d queued", f.running, f.queued), rows, group, v)
}

// A shared table keeps multiple devices comparable without a full chart
// per card. The rightmost sample is the newest observation.
func (d *dashboard) gpuTable(w int, cards []cardReading, v tableWindow) []string {
	grid := tableColumns(w)
	node, model, history := firstColumn, grid.second+stateColumn-4, grid.tail
	row := func(host, id, name, busy, used, total, peak, trend string) string {
		return cell(host, node-1) + " " + cell(id, 4) + cell(name, model-1) + " " + rightCell(busy, countColumn) + memoryCells(used, total, peak) + trend
	}
	gap := groupGap[:min(len(groupGap), history-4)]
	title := "GPU LOAD HISTORY"
	if history < len(gap)+len(title) {
		title = "HISTORY"
	}
	if history < len(gap)+len(title) {
		title = "LOAD"
	}
	rows := []string{d.paint(columnHead, row("NODE", "#", "MODEL", "BUSY", "VRAM", "TOTAL", "PLAN PEAK", cell(gap+title, history)))}
	if len(cards) == 0 {
		rows = append(rows, d.paint(dim, cell("No ready GPUs", w-4)))
	}
	for _, c := range cards[v.top:v.end()] {
		used, total, peak := c.memory.values()
		spark := c.history.spark(history - len(gap))
		style := teal
		if c.model == "simulated" {
			// This column compares physical GPU load exclusively.
			spark = "—"
		} else if len(c.history.levels) > 0 {
			if c.history.levels[len(c.history.levels)-1] >= 80 {
				style = green
			}
		}
		graph := d.paint(style, rightCell(spark, history))
		rows = append(rows, row(c.node, fmt.Sprint(c.number), strings.TrimPrefix(c.model, "NVIDIA "), c.busy, used, total, peak, graph))
	}
	count := fmt.Sprintf("%d cards", len(cards))
	if len(cards) == 1 {
		count = "1 card"
	}
	return d.tablePanel(w, "GPUs", count, rows, grid.memoryGroup(w), v)
}
