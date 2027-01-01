package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/runcheck"
	"github.com/rivo/uniseg"
)

// A field occupies one row until expanded. Headings are not selectable.
// Keep the original value separate from the fixed-width preview.
type detailSheet struct {
	d            *dashboard
	width        int
	lines        []string
	fields       []detailField
	group, owner string
}

func (s *detailSheet) line(style, text string) {
	s.lines = append(s.lines, s.d.paint(style, cell("  "+text, s.width)))
}

func (s *detailSheet) section(title string) {
	s.group, s.owner = title, ""
	s.line(teal, title)
}

func (s *detailSheet) item(style, title, text string) {
	preview := cell("  "+text, s.width)
	s.track(title, text, preview)
	s.lines = append(s.lines, s.d.paint(style, preview))
}

func (s *detailSheet) field(label string, value any) {
	text := fmt.Sprint(value)
	style := ""
	preview := text
	if text == "" {
		preview = "—"
		if label == "Description" {
			preview = "Not set"
		}
		style = dim
	}
	if label == "State" || label == "Presence" || label == "Resources" {
		style = jobStyle(text)
	}
	// Two cells of indent, up to 13 for the label and one for the gap.
	// Keep at least 11 cells for the value on narrow terminals.
	valueColumn := min(16, s.width-11)
	name := label
	if label == "Description" && valueColumn < 14 {
		name = "Desc"
	}
	key := cell("  "+name, valueColumn-1) + " "
	preview = cell(strings.ReplaceAll(preview, "\n", " ↵ "), s.width-valueColumn)
	s.track(label, text, key+preview)
	s.lines = append(s.lines, s.d.paint(dim, key)+s.d.paint(style, preview))
}

func (s *detailSheet) wrap(text string) {
	for line := range strings.SplitSeq(text, "\n") {
		g := uniseg.NewGraphemes(safeText(line))
		var b strings.Builder
		used := 0
		for g.Next() {
			if used+g.Width() > s.width-2 {
				s.line("", b.String())
				b.Reset()
				used = 0
			}
			b.WriteString(g.Str())
			used += g.Width()
		}
		s.line("", b.String())
	}
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (s *detailSheet) job(j *control.Job) {
	d := s.d
	node, state, why := jobLine(d.view, j)
	r := j.Spec.Requires
	g := r.GPU
	cards := describeSpec(j.Spec).count
	if g.IsZero() {
		cards = "0 (CPU only)"
	}
	runtime := j.Spec.Environment.Runtime
	if runtime == "" {
		runtime = "native"
	}
	if j.Spec.Environment.Package != "" {
		runtime = j.Spec.Environment.Package
	}
	s.item(teal, "Name", j.Spec.Name)
	s.field("State", state)
	s.field("Reason", why)
	s.field("Description", j.Spec.Description)
	if j.Result != "" {
		s.field("Closed", closedTime(j, "2006-01-02 15:04"))
	} else {
		s.field("Progress", progress(d.view, j))
	}
	s.field("Node", node)
	s.field("Priority", priority(j.Priority))
	s.field("Intent", j.Intent)
	s.field("Attempts", len(j.Attempts))
	s.section("Resources")
	s.field("GPUs", cards)
	if g.SameAs != "" {
		s.field("Same GPUs as", g.SameAs)
	}
	s.field("VRAM / GPU", g.VRAM)
	s.field("Host RAM", r.RAM)
	if pss := jobPSS(d.view, j); pss != "" {
		s.field("RAM (PSS)", pss)
	}
	s.field("Access", jobAccess(r.Scope()))
	s.field("Environment", runtime)
	if selected, ok := j.Inputs["gdac-environment"]; ok {
		s.field("Selected", selected.Version)
	}
	if len(j.Publications) > 0 {
		s.section("Publications")
		for _, ref := range slices.Sorted(maps.Keys(j.Publications)) {
			s.owner = ref
			p := j.Publications[ref]
			s.field(ref, p.Status+" ("+p.Path+")")
			if p.Error != "" {
				s.field("Error", p.Error)
			}
		}
	}
	s.section("Scheduling")
	s.field("Queue order", j.Sequence)
	s.field("Can preempt", yes(domain.Enabled(j.Spec.CanPreempt)))
	s.field("Preemptible", yes(domain.Enabled(j.Spec.Preemptible) && j.Spec.Commands.Interrupt != "" && j.Spec.Commands.Resume != ""))
	s.field("Auto-transfer", yes(j.Spec.AutoTransfer))
	s.field("Started", yes(j.Started))
	s.field("Result", j.Result)
	s.field("Job ID", j.ID)
	if j.Allocation != nil {
		s.section("Current allocation")
		s.field("RAM", j.Allocation.RAM)
		for _, gpu := range slices.Sorted(maps.Keys(j.Allocation.VRAM)) {
			s.owner = gpu
			s.field("VRAM", j.Allocation.VRAM[gpu])
			s.field("GPU ID", gpu)
		}
		for _, id := range j.Allocation.WaitsFor {
			s.owner = id
			s.field("Waits for", shortID(d.view.Jobs, id))
		}
	}
	if len(j.Spec.Require)+len(j.Spec.When) > 0 {
		s.section("Dependencies")
		for _, ref := range j.Spec.Require {
			s.owner = ref
			s.field("Require", ref)
		}
		for _, ref := range j.Spec.When {
			s.owner = ref
			s.field("When", ref)
		}
	}
	for _, alias := range slices.Sorted(maps.Keys(r.Packages)) {
		p := r.Packages[alias]
		s.section("Input")
		s.owner = alias
		s.field("Alias", alias)
		s.field("Package", p.Name+"@"+p.Version)
		if selected, ok := j.Inputs[alias]; ok {
			s.field("Selected", selected.Version)
		}
	}
	// Most recent attempt first. The raw view also includes all scripts,
	// environment configuration, placement preferences and command IDs.
	for i := len(j.Attempts) - 1; i >= 0; i-- {
		a := j.Attempts[i]
		s.section(fmt.Sprintf("Attempt %d", i+1))
		s.field("Node", a.Node)
		if a.Forgotten {
			s.field("Forgotten", "yes")
		}
		s.field("Released", yes(a.Released))
		s.field("Interrupted", a.Interrupted)
		for _, card := range a.GPUs {
			s.owner = card
			s.field("GPU ID", card)
		}
		for _, cmd := range a.Commands() {
			s.owner = cmd.ID
			s.field(cmd.Kind, cmd.Phase)
			if cmd.Phase == control.Exited {
				s.field("Exit code", cmd.Code)
			}
			if cmd.Reason != "" {
				s.field("Reason", cmd.Reason)
			}
			if cmd.Detail != "" {
				s.field("Detail", cmd.Detail)
			}
		}
	}
}

func (s *detailSheet) node(id string) {
	d := s.d
	facts, registered := d.view.Fleet[id]
	n := facts.Hardware
	role, _ := d.nodeStatus(id)
	h := nodeHealth(d.view, id)
	plan, planned := d.view.Plan.Nodes[id]
	s.item(teal, "Node", id)
	s.field("Presence", h.Presence)
	if h.Readiness != "" {
		s.field("Resources", h.Readiness)
	}
	if h.LastSeenAt > 0 {
		s.field("Last seen", time.UnixMilli(h.LastSeenAt).Format("15:04:05 MST"))
	}
	if why := d.nodeReason(id); why != "" {
		s.field("Reason", why)
	}
	s.field("Role", role)
	if access := d.members[id].Access; access.Valid() {
		s.field("Access", access)
	}
	s.field("Leader", yes(id == d.view.Leader))
	s.field("Endpoint", d.view.Endpoints[id])
	if !registered {
		s.item(amber, "Status", "Waiting for node registration")
		return
	}
	if role == "voter" {
		s.item("", "Status", "Voting node · no compute resources")
		return
	}
	if role == "entry" {
		s.section("Relay and packages")
		s.item("", "Role", "Non-voting entry node")
		s.item("", "Resources", "No compute resources assigned")
		return
	}
	s.field("GPUs", len(n.GPUs))
	s.field("Host RAM", n.RAM)
	usedRAM := ""
	if n.External.VRAM != nil && h.Readiness == "ready" {
		usedRAM = n.External.RAM.String()
	}
	s.field("RAM used", usedRAM)
	ram := ""
	if planned {
		ram = plan.Peak.RAM.String()
	}
	s.field("RAM peak", ram)

	for i, g := range n.GPUs {
		s.section(fmt.Sprintf("GPU %d", i))
		s.group, s.owner = "GPU", g.UUID
		s.field("Model", g.Model)
		s.field("VRAM", g.VRAM)
		peak, used := "", ""
		if planned {
			peak = plan.Peak.VRAM[g.UUID].String()
		}
		if v, ok := n.External.VRAM[g.UUID]; ok && h.Readiness == "ready" {
			used = v.String()
		}
		s.field("Plan peak", peak)
		s.field("Used", used)
		if h.Readiness == "ready" {
			s.field("Busy", usage(g))
		}
		s.field("Name", g.Name)
		s.field("Vendor", g.Vendor)
		s.field("Labels", strings.Join(g.Labels, ", "))
		s.field("UUID", g.UUID)
	}
	if len(facts.Runtimes) > 0 {
		s.section("Runtimes")
		for _, kind := range runcheck.Names() {
			if v, ok := facts.Runtimes[kind]; ok {
				s.field(kind, runtimeLabel(v))
			}
		}
	}
	s.section("Node settings")
	s.field("Sharing", yes(n.Concurrent))
	s.field("Backfill", yes(n.Backfill))
	s.field("Auto-transfer", yes(!facts.DeclineAuto))
	if facts.Policy != nil {
		s.field("CPU-only jobs", n.CPULimit())
		s.field("Parallel prep", facts.Policy.Parallel())
		s.field("Lookahead", facts.Policy.Lookahead())
		s.field("Auto GC", yes(facts.Policy.AutomaticGC()))
		s.field("Retention", facts.Policy.Retention())
	}
	s.field("Labels", strings.Join(n.Labels, ", "))
	sample := ""
	if facts.SampledAt > 0 {
		sample = time.UnixMilli(facts.SampledAt).Format("15:04:05 MST")
	}
	s.field("Sample", sample)
	if plan.Blocked != "" {
		s.field("Blocked", plan.Blocked)
	}
	s.section("Jobs with allocations")
	count := 0
	for _, key := range slices.Sorted(maps.Keys(d.view.Jobs)) {
		j := d.view.Jobs[key]
		if a := j.Latest(); a != nil && a.Node == id && j.Allocation != nil {
			_, state, _ := jobLine(d.view, j)
			s.owner = key
			s.field(shortID(d.view.Jobs, key), j.Spec.Name)
			s.field("State", state)
			count++
		}
	}
	if count == 0 {
		s.item(dim, "Jobs", "None")
	}
}

func (d *dashboard) inspector(width, rows int) []string {
	s := detailSheet{d: d, width: width}
	title := "Job"
	if d.tab == nodesTab {
		title = "Node"
	}
	if d.selected == "" {
		s.line(dim, "No selection")
	} else if d.raw {
		var record any
		if d.tab == jobsTab {
			j := d.view.Jobs[d.selected]
			node, state, why := jobLine(d.view, j)
			fields := map[string]any{"job": j, "node": node, "state": state, "progress": progress(d.view, j), "reason": why}
			if measured := currentUsage(d.view, j); measured != nil {
				fields["measured"] = measured
			}
			record = fields
		} else {
			id := d.selected
			role, state := d.nodeStatus(id)
			fields := map[string]any{"id": id, "role": role, "state": state, "health": nodeHealth(d.view, id), "endpoint": d.view.Endpoints[id]}
			record = fields
			if facts, ok := d.view.Fleet[id]; ok {
				fields["facts"] = facts
			}
			if plan, ok := d.view.Plan.Nodes[id]; ok {
				fields["preview"] = plan
			}
		}
		data, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			s.line(coral, err.Error())
		} else {
			s.wrap(string(data))
		}
	} else if d.tab == nodesTab {
		s.node(d.selected)
	} else {
		s.job(d.view.Jobs[d.selected])
	}
	if d.raw {
		title += " JSON"
	} else {
		title += " details"
	}
	d.scroll = max(0, min(d.scroll, len(s.lines)-rows))
	top, pos, total := d.scroll, d.scroll+1, len(s.lines)
	if len(s.fields) > 0 {
		top, pos, total = s.focus(rows)
	}
	indent, counter := "  ", fmt.Sprintf("%d / %d", pos, total)
	if width < 32 {
		indent, counter = " ", fmt.Sprintf("%d/%d", pos, total)
	}
	if !d.raw && d.detail.expanded && total > rows-1 {
		// The title stays pinned. Count only the lines of the value.
		counter = fmt.Sprintf("%d–%d/%d", pos, pos+rows-2, total)
	}
	heading := cell(indent+title, width-uniseg.StringWidth(counter)-1) + " " + counter
	panel := []string{d.paint(teal, cell(heading, width))}
	panel = append(panel, s.lines[top:min(len(s.lines), top+rows)]...)
	for len(panel) < rows+1 {
		panel = append(panel, strings.Repeat(" ", width))
	}
	return panel
}
