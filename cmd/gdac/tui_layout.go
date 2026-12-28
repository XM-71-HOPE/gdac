package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/domain"
	"github.com/rivo/uniseg"
)

// Paint only changed rows, in one write. Absolute cursor positions avoid a
// scroll on the last row. A resize invalidates both dimensions of the cache.
type terminalScreen struct {
	width, height int
	rows          []string
}

func (s *terminalScreen) draw(out io.Writer, frame string, width, height int) error {
	rows := strings.Split(frame, "\r\n")
	var b strings.Builder
	reset := width != s.width || height != s.height
	if reset {
		b.WriteString("\x1b[2J")
	}
	for i, line := range rows {
		if !reset && i < len(s.rows) && s.rows[i] == line {
			continue
		}
		fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[K", i+1, line)
	}
	if b.Len() != 0 {
		if _, err := io.WriteString(out, b.String()); err != nil {
			return err
		}
	}
	*s = terminalScreen{width, height, rows}
	return nil
}

// Alignment refers to terminal cells, never bytes or ANSI sequence lengths.
func rightCell(value string, size int) string {
	value = strings.TrimRight(cell(value, size), " ")
	return strings.Repeat(" ", size-uniseg.StringWidth(value)) + value
}

func centered(value string, size int) string {
	value = strings.TrimRight(cell(value, size), " ")
	return cell(strings.Repeat(" ", (size-uniseg.StringWidth(value))/2)+value, size)
}

func priority(p domain.Priority) string {
	value, _ := p.MarshalJSON()
	return strings.Trim(string(value), "\"")
}

func jobStyle(state string) string {
	switch state {
	case "running", "ready", "online":
		return green
	case "failed", "unknown", "offline", "unavailable":
		return coral
	case "paused", "preempted", "interrupting", "cancelling", "unconfirmed":
		return amber
	case "succeeded", "cancelled":
		return dim
	}
	return ""
}

// The compact state remains the short report / --state / narrow-screen
// summary. Only confirmed online nodes can be summarized by readiness.
func (d *dashboard) nodeStatus(id string) (role, state string) {
	role = "unknown"
	if m, ok := d.members[id]; ok {
		role = string(m.Kind())
	} else if id == d.view.Leader || len(d.view.Fleet[id].Hardware.GPUs) > 0 {
		role = "compute"
	}
	h := nodeHealth(d.view, id)
	if h.Presence == "online" && h.Readiness != "" {
		return role, h.Readiness
	}
	return role, h.Presence
}

func (d *dashboard) nodeReason(id string) string {
	if h := nodeHealth(d.view, id); h.Presence == "unconfirmed" {
		if d.view.Health == nil {
			return "Daemon does not report heartbeats"
		}
		return "Waiting for a fresh heartbeat"
	} else if h.Readiness == "unavailable" {
		return d.view.Fleet[id].Hardware.Unavailable
	}
	return ""
}

// The frame reserves the last terminal column, leaving 50 cells at 51 columns.
const narrowWidth = 50

func inspectorWidth(width int) int {
	return min(68, max(40, width*45/100))
}

// Column sizes depend only on the terminal size. Keep the leading columns
// anchored when the inspector covers the optional columns on the right.
func (d *dashboard) listRow(id string, width, full int) string {
	marker, style := "  ", columnHead
	if id != "" {
		style = ""
	}
	var b strings.Builder
	leading := full - inspectorWidth(full) - 1
	if leading < 37 {
		leading = full
	}
	remaining := width - 2
	column := func(s string, n int) {
		n = min(n, remaining)
		if n <= 0 {
			return
		}
		b.WriteString(cell(s, n-1) + " ")
		remaining -= n
	}
	number := func(text string, size int) {
		size = min(size, remaining)
		column(rightCell(text, size-1), size)
	}
	if d.tab == nodesTab {
		name, role, state, gpus, ram, api := "NODE", "ROLE", "STATE", "GPUs", "HOST RAM", "ENDPOINT"
		presence, readiness := "PRESENCE", "RESOURCES"
		if id != "" {
			name = id
			role, state = d.nodeStatus(id)
			h := nodeHealth(d.view, id)
			presence, readiness = h.Presence, h.Readiness
			if readiness == "" {
				readiness = "—"
			}
			style = jobStyle(state)
			n := d.view.Fleet[id].Hardware
			gpus, ram = "-", "-"
			if state == "ready" {
				gpus, ram = fmt.Sprint(len(n.GPUs)), n.RAM.String()
			}
			api = d.view.Endpoints[id]
		}
		if width < 36 {
			column(name, remaining-12)
			column(state, 12)
		} else {
			if full < narrowWidth {
				column(name, remaining-24)
			} else {
				column(name, min(22, max(14, leading-35)))
				column(role, 9)
			}
			if remaining < 24 {
				// A side-by-side inspector covers the resources column.
				column(state, remaining)
			} else {
				column(presence, 12)
				column(readiness, 12)
			}
			if remaining >= 5 {
				number(gpus, 6)
			}
			if remaining >= 9 {
				number(ram, 15)
			}
			if remaining >= 9 {
				column(" "+api, remaining)
			}
		}
	} else {
		prefix, name, state, node, rank, step := "JOB", "NAME", "STATE", "NODE", "PRI", "PROGRESS"
		if d.query.scope == "closed" {
			step = "CLOSED"
		} else if d.query.scope == "all" {
			step = "STEP / CLOSED"
		}
		if id != "" {
			j := d.view.Jobs[id]
			prefix, name = shortID(d.view.Jobs, id), j.Spec.Name
			node, state, _ = jobLine(d.view, j)
			style = jobStyle(state)
			rank, step = priority(j.Priority), progress(d.view, j)
			if j.Result != "" {
				step = closedTime(j, "01-02 15:04")
			}
		}
		if full < narrowWidth {
			column(name, remaining-13)
			column(state, 13)
		} else {
			column(prefix, 11)
			column(name, min(max(14, min(30, full/5)), leading-27))
			column(state, 14)
			if remaining >= 5 {
				number(rank, 8)
			}
			if remaining >= 8 {
				column(" "+node, 16)
			}
			if remaining >= 9 {
				column(step, remaining)
			}
		}
	}
	if id != "" && id == d.selected {
		marker, style = "› ", highlight
	}
	return d.paint(style, marker+b.String()+strings.Repeat(" ", remaining))
}

func (d *dashboard) summary(width int) (string, string) {
	if d.selected == "" {
		return "", ""
	}
	// Value and label origins depend only on terminal width. An error or
	// waiting reason has its own line and cannot displace a resource field.
	if width < narrowWidth {
		if d.tab == nodesTab {
			role, _ := d.nodeStatus(d.selected)
			return " Node  " + d.selected, " Role  " + role
		}
		j := d.view.Jobs[d.selected]
		if j.Result != "" {
			return " Job   " + j.Spec.Name, " Closed  " + closedTime(j, "01-02 15:04")
		}
		return " Job   " + j.Spec.Name, " Live  " + progress(d.view, j)
	}
	offset := min(38, width/2)
	fields := func(label, value, second, status, third, amount, last, extra string) string {
		line := "  " + cell(label, 10) + cell(value, offset-13) + " " + cell(second, 10)
		if width < 84 {
			return line + status
		}
		line += cell(status, 14) + " " + cell(third, 10)
		if width < 108 {
			return line + amount
		}
		return line + cell(amount, 13) + " " + cell(last, 10) + extra
	}
	if d.tab == nodesTab {
		role, state := d.nodeStatus(d.selected)
		n := d.view.Fleet[d.selected].Hardware
		shared, backfill, ram, gpus := "—", "—", "—", "—"
		if state == "ready" {
			shared, backfill, ram, gpus = yes(n.Concurrent), yes(n.Backfill), n.RAM.String(), fmt.Sprint(len(n.GPUs))
		}
		return fields("Node", d.selected, "State", state, "GPUs", gpus, "Sharing", shared),
			fields("Role", role, "Leader", yes(d.selected == d.view.Leader), "Host RAM", ram, "Backfill", backfill)
	}
	j := d.view.Jobs[d.selected]
	node, state, _ := jobLine(d.view, j)
	r := j.Spec.Requires
	label, value := "Progress", progress(d.view, j)
	if j.Result != "" {
		label, value = "Closed", closedTime(j, "01-02 15:04")
	}
	return fields("Job", j.Spec.Name, "State", state, "Attempts", fmt.Sprint(len(j.Attempts)), "Intent", string(j.Intent)),
		fields(label, value, "Node", node, "VRAM/GPU", r.GPU.VRAM.String(), "Host RAM", r.RAM.String())
}

func (d *dashboard) reason() string {
	if d.selected == "" {
		return ""
	}
	if d.tab == nodesTab {
		if why := d.nodeReason(d.selected); why != "" {
			return why
		}
		return d.view.Plan.Nodes[d.selected].Blocked
	}
	_, _, why := jobLine(d.view, d.view.Jobs[d.selected])
	return why
}

// Keep the typing cursor visible even for long paths or confirmation prompts.
func (d *dashboard) message(width int) string {
	if d.prompt != "" {
		label := d.prompt
		if strings.HasSuffix(label, "? Type yes") {
			label = strings.Replace(label, d.target, shortID(d.view.Jobs, d.target), 1)
			if uniseg.StringWidth(label) > width-10 {
				label = "Cancel? Type yes"
				if strings.HasPrefix(d.prompt, "Resume on") {
					label = "Resume to cancel? Type yes"
				}
			}
		}
		prefix := "  " + label + " > "
		if width < narrowWidth {
			switch {
			case strings.HasPrefix(d.prompt, "Resume on"):
				label = "Resume+cancel?"
			case strings.HasPrefix(d.prompt, "Cancel "):
				label = "Cancel?"
			case strings.HasPrefix(label, "Submit"):
				label = "Submit"
			}
			prefix = " " + label + " > "
			if strings.HasSuffix(d.prompt, "? Type yes") {
				prefix = label + " yes>"
			}
		}
		return prefix + d.visible(width-uniseg.StringWidth(prefix))
	}
	note := d.notice
	if d.menu != nil {
		note = "" // The response belongs to the foreground menu.
	}
	if why := d.reason(); why != "" && note == "" {
		note = cell("Reason", 10) + why
	}
	line := "  " + note
	if d.filter != "" && d.tab == jobsTab {
		space := min(30, width/2)
		line = cell(line, width-space) + "  Filter  " + d.filter
	}
	return line
}

// Align the status and recent totals under Overview where space permits.
func statusColumn(width int) int {
	return min(31, width-27)
}

func (d *dashboard) heading(width, index, total int) []string {
	leader := d.view.Leader
	if leader == "" {
		leader = "electing"
	}
	if width < narrowWidth {
		tabs := ""
		titles := []string{"1 Jobs", "2 Nodes", "3 Overview", "4 Templates"}
		if width < 42 {
			titles = []string{"1 Jobs", "2 Nodes", "3 GPU", "4 Tpl"}
		}
		if width < 31 {
			titles = []string{"1 Jobs", "2 Node", "3 G", "4T"}
		}
		if width < 25 {
			titles = []string{"1 Jobs", "2 Node", "3", "4T"}
		}
		spaces := width
		for id, title := range titles {
			spaces -= len(title) + 2
			if dashboardTab(id) == d.tab {
				tabs += d.paint(teal, "["+title+"]")
			} else {
				tabs += d.paint(dim, " "+title+" ")
			}
		}
		status := " Scheduler  " + leader
		style := dim
		if d.offline == accessDenied {
			style, status = coral, " "+accessDenied
		} else if d.offline != "" {
			style, status = coral, " Disconnected · "+d.offline
		} else if d.view.Access == cluster.Viewer {
			status = " Viewer · " + leader
		}
		tabs += strings.Repeat(" ", spaces)
		return []string{tabs, d.paint(style, cell(status, width))}
	}
	header := d.paint(teal, "  GDAC   ")
	slots := 9
	labels := []string{"1 Jobs", "2 Nodes", "3 Overview", "4 Templates"}
	if width < 59 {
		labels[3] = "4 Tpl"
	}
	gap := "  "
	if width < 53 {
		gap = ""
	}
	for id, label := range labels {
		slots += len(label) + 2 + len(gap)
		if dashboardTab(id) == d.tab {
			if d.color {
				header += d.paint(activeTab, " "+label+" ")
			} else {
				header += "[" + label + "]"
			}
		} else {
			header += d.paint(dim, " "+label+" ")
		}
		header += gap
	}
	info := cell("  Scheduler  "+leader, statusColumn(width)-2) + "  Refresh 1s"
	if d.view.Access == cluster.Viewer {
		info += "    Viewer"
	}
	style := dim
	if d.offline == accessDenied {
		style, info = coral, "  Access denied · ask an Admin for Viewer access"
	} else if d.offline != "" {
		style, info = coral, "  Disconnected · last snapshot    "+d.offline
	}
	if d.tab == overviewTab && width >= 93 {
		size := min(49, width-slots)
		status := cell("Scheduler  "+leader, size-12) + "  Refresh 1s"
		if d.offline == accessDenied {
			status = accessDenied
		} else if d.offline != "" {
			status = "Disconnected · last snapshot"
		}
		return []string{header + strings.Repeat(" ", width-slots-size) + d.paint(style, cell(status, size))}
	}
	tail := ""
	if total > 0 && width >= slots+16 && d.tab != overviewTab {
		tail = "  " + rightCell(fmt.Sprint(index), 5) + " / " + cell(fmt.Sprint(total), 6)
	}
	header += d.paint(dim, strings.Repeat(" ", width-slots-len(tail))+tail)
	return []string{header, d.paint(style, cell(info, width))}
}

func (d *dashboard) frame(width, height int) string {
	width-- // Leave the wrap column unused, even in a full-width highlight.
	if width < 23 || height < 12 {
		return cell("Need 24×12 · q quit", max(1, width))
	}
	var lines []string
	switch {
	case d.currentLog() != nil:
		lines = d.logRows(width, height)
	case d.tab == templatesTab:
		lines = d.templateRows(width, height)
	case d.tab == overviewTab:
		lines = d.overview(width, height)
	default:
		lines = d.listRows(width, height)
		if d.menu != nil && d.draft == nil {
			d.overlayActions(lines, width)
		}
		if d.filters != nil {
			d.overlayFilter(lines, width)
		}
	}
	if d.command != nil && !d.command.hidden {
		d.drawCommand(lines, width)
	}
	if d.draft != nil {
		d.drawDraft(lines, width)
	}
	return strings.Join(lines, "\r\n")
}

// Return the cells in [start, end) from a rendered row. Only paint() can
// emit escape sequences here. Close each style within the slice so a list
// highlight cannot bleed into a popup. Blank out partially covered glyphs.
func (d *dashboard) rowCells(row string, start, end int) string {
	var out strings.Builder
	style := ""
	for col := 0; row != "" && col < end; {
		text, next, _ := strings.Cut(row, "\x1b[")
		var part strings.Builder
		g := uniseg.NewGraphemes(text)
		for col < end && g.Next() {
			stop := col + g.Width()
			if col >= start && stop <= end {
				part.WriteString(g.Str())
			} else if stop > start {
				part.WriteString(strings.Repeat(" ", min(stop, end)-max(col, start)))
			}
			col = stop
		}
		if part.Len() > 0 {
			out.WriteString(d.paint(style, part.String()))
		}
		style, row, _ = strings.Cut(next, "m")
		if style == "0" {
			style = ""
		}
	}
	return out.String()
}

// A template is local. Creating one doesn't need permission to submit jobs.
func (d *dashboard) emptyListMessage() (string, string) {
	const create = "Press n to create one."
	switch {
	case d.tab == templatesTab:
		return "No templates yet.", create
	case d.view.Access == cluster.None:
		return accessDenied, ""
	case d.offline != "" && d.view.Leader == "":
		return "Waiting for data.", ""
	case d.tab == nodesTab:
		return "No nodes available.", ""
	case len(d.view.Jobs) == 0:
		if d.writeRestriction() != "" {
			return "No jobs yet.", ""
		}
		return "No jobs yet.", create
	case d.filter != "":
		return "No matching jobs.", "Press / to search."
	case d.query.state != "" || d.query.node != "" || d.query.since != 0:
		return "No matching jobs.", "Press f to filter."
	case d.query.scope == "closed":
		return "No closed jobs.", "Press a to show all."
	default:
		return "No open jobs.", "Press a to show all."
	}
}

func (d *dashboard) emptyListRow(i, width int) string {
	title, hint := d.emptyListMessage()
	if hint != "" && 2+len(title)+1+len(hint) <= width {
		title, hint = title+" "+hint, ""
	}
	indent := "  "
	if len(hint)+len(indent) > width {
		indent = " "
	}
	if i == 0 {
		return indent + title
	}
	return indent + hint
}

func (d *dashboard) emptyListKeys(width int, line func(string, string)) {
	help := " Tab view  q quit"
	if width >= narrowWidth {
		help = "  Tab view  o overview  q quit"
	}
	line(dim, help+d.commandKey(width, len(help)))
	switch {
	case d.tab == templatesTab:
		if width >= narrowWidth {
			line("", "  n new template  r refresh")
		} else {
			line("", " n new  r refresh")
		}
	case d.tab == nodesTab || d.view.Access == cluster.None:
		line("", "")
	case d.view.Access == cluster.Viewer && width >= narrowWidth:
		line("", "  Read-only  f filters  "+cell(d.scopeKey(), 8)+"/ search")
	case d.view.Access == cluster.Viewer:
		line("", " f filter / find "+d.scopeKey())
	case width >= narrowWidth && d.offline == "":
		line("", "  n new job  s submit  f filters  "+cell(d.scopeKey(), 8)+"/ search")
	case width >= 36 && d.offline == "":
		line("", " n new  s submit  f filter  "+d.scopeKey())
	default:
		line("", " n new  f filter "+d.scopeKey())
	}
}

func (d *dashboard) scopeKey() string {
	if d.query.scope == "all" {
		return "a open"
	}
	return "a all"
}

func (d *dashboard) listRows(width, height int) []string {
	compact := height < 18
	d.page = height - 10
	if d.tab == jobsTab {
		d.page-- // The scope and recent results have their own row.
	}
	if compact {
		d.page += 2
	}
	ids := d.ids()
	d.selectRow(ids, 0)
	left, right := width, 0
	if d.details && d.selected != "" {
		right = inspectorWidth(width)
		left = width - right - 1
		if left < 37 {
			left, right = 0, width
		}
	}
	lines := d.heading(width, slices.Index(ids, d.selected)+1, len(ids))
	line := func(style, text string) { lines = append(lines, d.paint(style, cell(text, width))) }
	rule := func(joint string) string {
		if left == 0 || right == 0 {
			return strings.Repeat("─", width)
		}
		return strings.Repeat("─", left) + joint + strings.Repeat("─", right)
	}
	if d.tab == jobsTab {
		lines = append(lines, d.jobStripe(width, time.Now().UnixMilli()))
	}
	line(edge, rule("┬"))
	var panel []string
	if right > 0 {
		panel = d.inspector(right, d.page)
	}
	for i := -1; i < d.page; i++ {
		var row string
		if left > 0 {
			switch {
			case i < 0:
				row = d.listRow("", left, width)
			case i+d.top < len(ids):
				row = d.listRow(ids[i+d.top], left, width)
			case len(ids) == 0 && i < 2:
				row = d.paint(dim, cell(d.emptyListRow(i, left), left))
			default:
				row = strings.Repeat(" ", left)
			}
		}
		if right > 0 {
			if left > 0 {
				row += d.paint(edge, "│")
			}
			row += panel[i+1]
		}
		lines = append(lines, row)
	}
	line(edge, rule("┴"))
	if !compact {
		a, b := d.summary(width)
		line(teal, a)
		line("", b)
	}
	message := d.message(width)
	if j := d.view.Jobs[d.selected]; d.tab == jobsTab && j != nil && j.Spec.Description != "" &&
		!d.details && d.draft == nil && strings.TrimSpace(message) == "" {
		line(dim, "  "+cell("Notes", 10)+j.Spec.Description)
	} else {
		line(amber, message)
	}
	if d.prompt != "" {
		indent, move := "  ", "←→ move  Ctrl+U clear"
		if width < narrowWidth {
			indent = " "
		}
		if width >= 38 {
			move = "←→ move  Home/End jump  Ctrl+U clear"
		}
		if width >= 60 {
			move = "←→ move  Home/End jump  Backspace/Del erase  Ctrl+U clear"
		}
		verb := "confirm"
		switch d.prompt {
		case "Filter":
			verb = "apply"
		case "Submit TOML or @template":
			verb = "submit"
		case "Priority":
			verb = "save"
		}
		line(dim, indent+move)
		keys := "Enter " + verb + "  Esc back"
		if len(indent+keys) <= width {
			keys = indent + keys
		}
		line("", keys)
		return lines
	}
	if d.selected == "" {
		d.emptyListKeys(width, line)
		return lines
	}
	switchScope := d.scopeKey()
	// Enter opens a menu for the selected row. Keep the key distinct
	// from the menu name and omit selection-only hints on an empty list.
	menu := "[Enter] Job menu"
	if d.tab == nodesTab {
		menu = "[Enter] Node menu"
	}
	if width < narrowWidth {
		line(dim, " jk move l info  q quit"+d.commandKey(width, 23))
		switch {
		case d.view.Access == cluster.None:
			line(amber, " "+accessDenied)
		case d.details:
			if d.view.Access == cluster.Viewer {
				line("", " J/K scroll  h back")
			} else if width >= 26 {
				line("", " "+menu+"  h back")
			} else {
				line("", " [Enter] Menu  h back")
			}
		case d.view.Access == cluster.Viewer && d.tab == jobsTab:
			line("", " f filter / find "+switchScope)
		case d.tab == nodesTab:
			line("", " "+menu)
		case width >= 42:
			line("", " "+menu+"  n new  f filter  "+switchScope)
		case width >= 34:
			line("", " "+menu+"  n new  f filter")
		case width >= 27:
			line("", " "+menu+"  f filter")
		default:
			line("", " [Enter] Menu  f filter")
		}
		return lines
	}
	help := "  ↑↓ select  Tab view  l info  o overview  q quit"
	if width >= 64 {
		help = "  ↑↓ select  Tab view  l details  o overview  "
		filter := ""
		if d.tab == jobsTab {
			filter = "/ search"
		}
		help += cell(filter, 10) + "q quit"
	}
	line(dim, help+d.commandKey(width, uniseg.StringWidth(help)))
	switch {
	case d.view.Access == cluster.None:
		line(amber, "  "+accessDenied)
	case d.details:
		mode := "v JSON"
		if d.raw {
			mode = "v summary"
		}
		controls := "  J/K scroll  PgUp/Dn page  " + cell(mode, 11) + "h close"
		if len(controls)+2+len(menu) <= width && d.view.Access != cluster.Viewer {
			controls += "  " + menu
		}
		line("", controls)
	case d.view.Access == cluster.Viewer && d.tab == jobsTab:
		line("", "  Read-only  f filters  "+cell(switchScope, 8)+"/ search")
	case d.view.Access == cluster.Viewer:
		line("", "  Read-only  "+menu+"  l details")
	case d.tab == nodesTab:
		line("", "  "+menu+"  l or → inspect node")
	default:
		keys := "  " + menu + "  n new"
		if width >= 55 {
			keys += "  s submit"
		}
		keys += "  f filters  " + cell(switchScope, 8)
		if d.view.Jobs[d.selected].Result == "" {
			if len(keys)+len("p pause  r resume  c cancel  + priority") <= width {
				keys += "p pause  r resume  c cancel  "
			}
			if len(keys)+len("+ priority") <= width {
				keys += "+ priority"
			}
		}
		line("", strings.TrimRight(keys, " "))
	}
	return lines
}
