package main

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"
)

type resourcePanel int

const (
	cardsPanel resourcePanel = iota
	nodesPanel
	claimsPanel
	panelCount
)

type overviewPanels struct {
	tiled, expanded bool
	focus           resourcePanel
	windows         [panelCount]tableWindow
}

type tableWindow struct {
	top, size, total int
	anchor           int
}

// Keep the requested row even when a larger window can fit the entire
// table. On membership changes keep the visible offset, not a stale End.
func (v *tableWindow) resize(size, total int) {
	if total != v.total {
		v.anchor = min(v.top, max(0, total-size))
	}
	v.size, v.total = size, total
	v.top = min(v.anchor, max(0, total-size))
}

func (v tableWindow) end() int { return min(v.total, v.top+v.size) }

func scrollOffset(k rune, top, size int) int {
	switch k {
	case keyUp, 'k':
		return max(0, top-1)
	case keyDown, 'j':
		return top + 1
	case keyPgUp, 'u':
		return max(0, top-size)
	case keyPgDown, 'd':
		return top + size
	case keyHome:
		return 0
	case keyEnd:
		return 1 << 30
	}
	return top
}

func (p *overviewPanels) input(k rune) bool {
	switch k {
	case 'g':
		p.focus = cardsPanel
	case 'n':
		p.focus = nodesPanel
	case 'a':
		p.focus = claimsPanel
	case '\r', '\n':
		p.expanded = !p.expanded
	case 27:
		if !p.expanded {
			return false
		}
		p.expanded = false
	case 'h', keyLeft:
		return false
	case keyUp, keyDown, keyPgUp, keyPgDown, keyHome, keyEnd, 'j', 'k', 'd', 'u':
		v := &p.windows[p.focus]
		next := min(scrollOffset(k, v.top, v.size), max(0, v.total-v.size))
		if next != v.top || k == keyHome || k == keyEnd {
			v.top, v.anchor = next, next
			if k == keyEnd {
				v.anchor = max(0, v.total-1)
			}
		}
	default:
		return false
	}
	return true
}

func (d *dashboard) panelKeys(w int) string {
	var out strings.Builder
	out.WriteString(" ")
	used := 1
	for i, label := range []string{"g GPUs", "n Nodes", "a Allocations"} {
		if resourcePanel(i) == d.panels.focus {
			if d.color {
				out.WriteString(d.paint(activeTab, " "+label+" "))
			} else {
				out.WriteString("[" + label + "]")
			}
		} else {
			out.WriteString(d.paint(dim, " "+label+" "))
		}
		used += len(label) + 2
	}
	action := "expand"
	if d.panels.expanded {
		action = "restore"
	}
	keys := "  ↑↓ scroll  Enter " + cell(action, 7) + "  o back  q quit"
	if w >= 99 {
		keys = "  ↑↓ scroll  PgUp/Dn page  Enter " + cell(action, 7) + "  o back  Tab view  q quit"
	}
	keys += d.commandKey(w-used, uniseg.StringWidth(keys))
	return out.String() + d.paint(dim, cell(keys, w-used))
}

// The resource summary, table headings and borders stay pinned. Divide
// remaining rows between devices, nodes and allocations. Jobs arriving or
// completing must not shift the boundaries of the tables above them.
func (d *dashboard) devicePanels(w, height int, f fleetSummary) []string {
	p := &d.panels
	slots := height - 9 // three tables with a title, header and bottom rule
	nodes := min(max(1, len(f.nodes)), slots/3)
	cards := min(max(1, len(f.cards)), slots-nodes-1, (slots-nodes)/2+1)
	chart := len(f.cards) == 1 && height >= 16
	if chart {
		// The single-card chart occupies eight rows including borders.
		cards = 5
		nodes = min(nodes, slots-cards-1)
	}
	sizes := [panelCount]int{cards, nodes, slots - cards - nodes}
	totals := [panelCount]int{len(f.cards), len(f.nodes), len(f.claims)}
	var rows []string
	for id := cardsPanel; id < panelCount; id++ {
		n := sizes[id]
		if p.expanded {
			if id != p.focus {
				continue
			}
			n = height - 3
		}
		v := &p.windows[id]
		v.resize(n, totals[id])
		if id == cardsPanel && len(f.cards) == 1 && (chart || p.expanded) {
			rows = append(rows, d.gpuPanel(w, n+3, f.cards[0])...)
			continue
		}
		switch id {
		case cardsPanel:
			rows = append(rows, d.gpuTable(w, f.cards, *v)...)
		case nodesPanel:
			rows = append(rows, d.nodePanel(w, f, *v)...)
		case claimsPanel:
			rows = append(rows, d.allocationPanel(w, f, *v)...)
		}
	}
	return rows
}

// Only render visible data. The footer identifies the range without
// competing for space with the summary and unit markers on the top rule.
func (d *dashboard) tablePanel(w int, title, note string, rows []string, group memoryGroup, v tableWindow) []string {
	for len(rows) < v.size+1 {
		rows = append(rows, strings.Repeat(" ", w-4))
	}
	panel := d.panel(w, title, note, rows, group)
	if v.total > v.size {
		label := fmt.Sprintf(" %d–%d / %d ", v.top+1, v.end(), v.total)
		panel[len(panel)-1] = d.paint(edge, "╰") + d.paint(teal, label) + d.paint(edge, strings.Repeat("─", w-2-len([]rune(label)))+"╯")
	}
	return panel
}
