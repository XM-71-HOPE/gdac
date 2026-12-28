package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Edit a copy. Refreshes keep showing the applied list until Enter.
type filterMenu struct {
	query   jobQuery
	index   int
	nodes   []string
	editing bool
	lineEditor
	err string
}

var filterLabels = []string{"Scope", "State", "Node", "Closed in", "Sort by", "Order"}
var jobScopes = []string{"", "closed", "all"}
var jobWindows = []time.Duration{0, time.Hour, recentWindow, 7 * recentWindow, 30 * recentWindow}

func (d *dashboard) openFilter() {
	nodes := map[string]bool{"": true, d.query.node: true}
	for _, id := range d.nodeIDs() {
		nodes[id] = true
	}
	// A retired node can still have history.
	for _, j := range d.view.Jobs {
		if a := j.Latest(); a != nil && a.Node != "" {
			nodes[a.Node] = true
		}
	}
	d.filters = &filterMenu{query: d.query, nodes: slices.Sorted(maps.Keys(nodes))}
}

func cycle[T comparable](values []T, current T, by int) T {
	i := max(0, slices.Index(values, current))
	return values[(i+by+len(values))%len(values)]
}

func (q *jobQuery) setScope(scope string) {
	q.scope = scope
	if scope == "" && q.sort == "closed" {
		q.sort = ""
	}
	if scope != "closed" {
		q.since = 0
	}
	if scope == "" && slices.Contains(closedStates, q.state) || scope == "closed" && slices.Contains(openStates, q.state) || scope == "all" {
		q.state = ""
	}
}

func (q *jobQuery) setWindow(window time.Duration) {
	if window != 0 {
		q.setScope("closed")
	}
	q.since = window
}

func (m *filterMenu) change(by int) {
	q := &m.query
	switch m.index {
	case 0:
		q.setScope(cycle(jobScopes, q.scope, by))
	case 1:
		states := append(append([]string{""}, closedStates...), openStates...)
		q.state = cycle(states, q.state, by)
		if slices.Contains(closedStates, q.state) {
			q.setScope("closed")
		}
		if slices.Contains(openStates, q.state) {
			q.setScope("")
		}
	case 2:
		q.node = cycle(m.nodes, q.node, by)
	case 3:
		q.setWindow(cycle(jobWindows, q.since, by))
	case 4:
		q.sort = cycle(jobSorts, q.sort, by)
		if q.sort == "closed" && q.scope == "" {
			q.setScope("closed")
		}
	case 5:
		q.order = cycle(jobOrders, q.order, by)
	}
}

func (d *dashboard) filterInput(k rune) {
	m := d.filters
	if m.editing {
		switch k {
		case 27:
			m.editing = false
			m.err = ""
		case '\r', '\n':
			value, err := windowDuration(string(m.text))
			if err != nil {
				m.err = "Use 30m, 24h or 7d"
				return
			}
			m.query.setWindow(value)
			m.editing = false
			m.err = ""
		default:
			m.edit(k)
			m.err = ""
		}
		return
	}
	switch k {
	case keyDown, 'j', '\t':
		m.index = (m.index + 1) % len(filterLabels)
	case keyUp, 'k', keyBackTab:
		m.index = (m.index + len(filterLabels) - 1) % len(filterLabels)
	case keyLeft, 'h':
		m.change(-1)
	case keyRight, 'l', ' ':
		m.change(1)
	case 'e':
		if m.index == 3 {
			m.editing = true
			m.setText("")
			if m.query.since != 0 {
				m.setText(windowText(m.query.since))
			}
		}
	case 'r':
		m.query = jobQuery{}
	case '\r', '\n':
		d.query = m.query
		d.filters = nil
		d.move(0)
	case 27, 'q':
		d.filters = nil
	}
}

func windowText(t time.Duration) string {
	switch {
	case t == 0:
		return "Any"
	case t > recentWindow && t%recentWindow == 0:
		return fmt.Sprintf("%dd", t/recentWindow)
	case t%time.Hour == 0:
		return fmt.Sprintf("%dh", t/time.Hour)
	case t%time.Minute == 0:
		return fmt.Sprintf("%dm", t/time.Minute)
	default:
		return t.String()
	}
}

func (q jobQuery) scopeText() string {
	switch q.scope {
	case "closed":
		return "Closed"
	case "all":
		return "All"
	}
	return "Open"
}

func (d *dashboard) overlayFilter(lines []string, width int) {
	m := d.filters
	q := m.query
	w := min(60, max(23, width*9/10))
	inner := w - 4
	label := min(16, inner/2)
	values := []string{q.scopeText(), q.state, q.node, windowText(q.since), q.sort, q.order}
	defaults := []string{"", "Any", "Any", "", "Auto", "Default"}
	var rows []string
	for i, field := range filterLabels {
		if label < 12 && i == 3 {
			field = "Window"
		}
		if label < 10 && i == 4 {
			field = "Sort"
		}
		value := values[i]
		if value == "" {
			value = defaults[i]
		}
		style, marker := "", "  "
		if i == m.index {
			style, marker = highlight, "› "
		}
		text := cell(marker+field, label) + cell(value, inner-label)
		if m.editing && i == 3 {
			text = "> " + m.visible(inner-2)
		}
		rows = append(rows, d.paint(style, text))
	}
	if len(lines) >= 15 {
		rows = append(rows, d.paint(edge, strings.Repeat("─", inner)))
		hint := []string{"Open, closed or all jobs", "State sets the scope", "Node of the latest attempt", "e custom duration · 30m, 24h, 7d", "Auto follows queue and closure order", "Priority ties keep queue order"}[m.index]
		if inner < 37 {
			hint = []string{"Open, closed or all", "Sets scope too", "Latest attempt", "e custom duration", "Auto uses scope", "Priority ties FIFO"}[m.index]
		}
		rows = append(rows, d.paint(dim, cell(hint, inner)))
	}
	keys, confirm := "↑↓ move  ←→ change", "Enter apply Esc back"
	if inner < 21 {
		confirm = "Enter OK  Esc back"
	}
	if inner >= 30 {
		keys = "↑↓ move  ←→ change  r reset"
	}
	if m.index == 3 && len(lines) < 15 {
		keys = "←→ set  e custom"
	}
	if m.editing {
		keys, confirm = "30m, 24h, 7d", "Enter set  Esc back"
	}
	if m.err != "" {
		keys = m.err
	}
	rows = append(rows, d.paint(dim, cell(keys, inner)), d.paint(teal, cell(confirm, inner)))
	d.overlayPanel(lines, d.panel(w, "Job filters", "", rows, memoryGroup{}), width, w)
}

// Scope and counters have fixed slots independent of the search results.
func (d *dashboard) jobStripe(width int, now int64) string {
	s := summarizeJobs(d.view, now)
	q := d.query
	scope := q.scopeText()
	if q.state != "" {
		scope = q.state
	}
	if q.since != 0 {
		window := windowText(q.since)
		if width < 39 && q.state == "" && len(scope)+len(window)+1 > width-17 {
			scope = window
		} else if width < 50 {
			scope = window + " " + scope
		} else {
			scope += " " + window
		}
	}
	if q.node != "" {
		scope += " @" + q.node
	}
	if q.sort != "" || q.order != "" {
		scope += " *"
	}
	var line string
	add := func(style, text string) { line += d.paint(style, text) }
	good, bad, stop := s.closed["succeeded"], s.closed["failed"], s.closed["cancelled"]
	style := dim
	if bad > 0 {
		style = coral
	}
	num := func(n, size int) string { return rightCell(fmt.Sprint(n), size) }
	switch {
	case width >= 76:
		col := statusColumn(width)
		add(teal, cell("  f "+scope, col-2))
		label := "  Last 24h  "
		if width-col < 51 {
			label = "  24h "
		}
		add(dim, label)
		success := dim
		if good > 0 {
			success = green
		}
		add(success, num(good, 4)+" succeeded")
		add(style, num(bad, 5)+" failed")
		add(dim, num(stop, 5)+" cancelled")
		if s.unknownTime > 0 && width >= 96 {
			add(dim, num(s.unknownTime, 5)+" undated")
		}
	case width >= 39:
		if width >= narrowWidth {
			add(teal, cell("  f "+scope, statusColumn(width)-1))
		} else {
			add(teal, " f "+cell(scope, width-31))
		}
		add(dim, " 24h"+num(s.closed.total(), 4)+" closed")
		add(style, num(bad, 4)+" failed")
	default:
		add(teal, " f "+cell(scope, width-17))
		add(dim, " 24h")
		add(style, num(bad, 3)+" failed")
	}
	return d.rowCells(line+strings.Repeat(" ", width), 0, width)
}
