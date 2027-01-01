package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/runcheck"
	"gdac/internal/scheduler"
	"github.com/rivo/uniseg"
)

func (r *report) totals(title string, counts stateCounts) {
	if len(counts) == 0 {
		r.heading(strings.TrimRight(title, " "))
		return
	}
	summary := counts.format(nil)
	if r.width > 0 && uniseg.StringWidth(title+"  "+summary) > r.width {
		r.heading(strings.TrimRight(title, " "))
		r.line(2, "", summary)
		return
	}
	fmt.Fprintln(r, r.style("1", title)+"  "+counts.format(r))
}

type jobSummary struct {
	open, closed      stateCounts
	unknownTime, held int
}

// Closure and resource release are independent. A closed job can still hold
// a reservation, and old daemons have no timestamp for a known outcome.
func summarizeJobs(st api.Status, now int64) jobSummary {
	s := jobSummary{open: stateCounts{}, closed: stateCounts{}}
	for _, j := range st.Jobs {
		if j.Result == "" {
			_, state, _ := jobLine(st, j)
			s.open[state]++
			continue
		}
		if recent(j, now, recentWindow) {
			s.closed[string(j.Result)]++
		}
		if j.ClosedAt <= 0 {
			s.unknownTime++
		}
		if j.Allocation != nil {
			s.held++
		}
	}
	return s
}

func (counts stateCounts) total() int {
	n := 0
	for _, count := range counts {
		n += count
	}
	return n
}

func (r *report) overview(d *dashboard, mode reportMode, now int64) {
	f := d.fleetCapacity()
	s := summarizeJobs(d.view, now)
	head := fmt.Sprintf("%d/%d online", f.online, len(f.nodes))
	if f.unconfirmed > 0 {
		head += fmt.Sprintf(", %d unconfirmed", f.unconfirmed)
	}
	head += fmt.Sprintf(", %d ready, %s", f.ready, counted(len(f.cards), "GPU"))
	live := fmt.Sprintf("%d open", s.open.total())
	last := fmt.Sprintf("%d closed in 24h", s.closed.total())
	if mode == statReport {
		if s.unknownTime > 0 {
			last += fmt.Sprintf(" (%d undated)", s.unknownTime)
		}
		fmt.Fprintln(r, r.style("1", head)+" · "+live+" · "+last)
		return
	}
	if d.view.Leader == "" {
		r.line(0, "33", "Waiting for a scheduler")
	} else {
		r.line(0, "", fmt.Sprintf("Scheduler on %s (term %d)", d.view.Leader, d.view.Term))
	}
	r.heading("Nodes  " + head)
	capacity := func(r *report) {
		var rows []reportRow
		for _, m := range []struct {
			name  string
			value memoryReading
		}{{"GPU VRAM", f.vram}, {"Host RAM", f.ram}} {
			used, total, peak := m.value.values()
			if used == "—" {
				used = ""
			}
			if peak == "—" {
				peak = ""
			}
			rows = append(rows, row(m.name, used, total, peak))
		}
		r.table([]string{"Ready capacity", "Used GiB", "Total GiB", "Plan peak GiB"}, rows, true)
	}
	jobs := func(r *report) {
		openLabel := fmt.Sprintf("Open jobs (%d)", s.open.total())
		recentLabel := fmt.Sprintf("Last 24h (%d)", s.closed.total())
		width := max(len(openLabel), len(recentLabel))
		r.totals(cell(openLabel, width), s.open)
		r.totals(cell(recentLabel, width), s.closed)
		if s.unknownTime > 0 {
			r.line(2, "2", fmt.Sprintf("Excluded from 24h totals: %d with unknown closure time", s.unknownTime))
		}
	}
	if mode == fullReport && f.ready > 0 {
		r.sections(capacity, jobs)
	} else {
		if mode == fullReport {
			fmt.Fprintln(r)
		}
		jobs(r)
	}
	var alerts []string
	for _, n := range f.nodes {
		if n.state == "offline" || n.state == "unavailable" || n.state == "unconfirmed" {
			line := n.id + "  " + n.state
			if n.reason != "" {
				line += "  " + n.reason
			}
			alerts = append(alerts, line)
		} else if blocked := d.view.Plan.Nodes[n.id].Blocked; blocked != "" {
			alerts = append(alerts, n.id+"  "+blocked)
		}
	}
	if s.open["unknown"] > 0 {
		alerts = append(alerts, "Unconfirmed execution. See gdac jobs --state unknown")
	}
	if s.held > 0 {
		alerts = append(alerts, fmt.Sprintf("Closed jobs still holding resources: %d", s.held))
	}
	if s.closed["failed"] > 0 {
		alerts = append(alerts, "Recent failures. See gdac jobs --state failed --since 24h")
	}
	if len(alerts) > 0 {
		fmt.Fprintln(r)
		r.line(0, "1;33", "Attention")
		for _, text := range alerts {
			r.line(2, "33", text)
		}
	}
	if mode == fullReport {
		r.hint("use \"gdac jobs\" or \"gdac nodes\" for details")
	}
}

type nodeRow struct {
	api.NodeHealth
	ID       string       `json:"id"`
	Role     string       `json:"role"`
	State    string       `json:"state"`
	Leader   bool         `json:"leader"`
	Endpoint string       `json:"endpoint"`
	Reason   string       `json:"reason,omitempty"`
	GPUs     int          `json:"gpus"`
	VRAM     domain.Bytes `json:"vram"`
	RAM      domain.Bytes `json:"ram"`
	Running  int          `json:"running"`
}

func (d *dashboard) nodeRows(q nodeQuery) []nodeRow {
	running := map[string]int{}
	for _, j := range d.view.Jobs {
		if a := j.Latest(); a != nil && j.Result == "" && !a.Released && a.Uncertain == "" && a.Main.Phase == control.Running {
			running[a.Node]++
		}
	}
	rows := []nodeRow{}
	for _, id := range d.nodeIDs() {
		role, state := d.nodeStatus(id)
		h := nodeHealth(d.view, id)
		if q.role != "" && role != q.role || q.state != "" && state != q.state ||
			q.presence != "" && h.Presence != q.presence || q.readiness != "" && h.Readiness != q.readiness {
			continue
		}
		n := nodeRow{ID: id, Role: role, State: state, NodeHealth: h, Reason: d.nodeReason(id), Leader: d.view.Leader == id, Endpoint: d.view.Endpoints[id]}
		if state == "ready" || state == "unavailable" {
			hw := d.view.Fleet[id].Hardware
			n.GPUs, n.RAM, n.Running = len(hw.GPUs), hw.RAM, running[id]
			for _, g := range hw.GPUs {
				n.VRAM += g.VRAM
			}
			if n.Reason == "" {
				n.Reason = d.view.Plan.Nodes[id].Blocked
			}
		}
		rows = append(rows, n)
	}
	return rows
}

func (r *report) nodes(nodes []nodeRow, mode reportMode) {
	presence, resources := stateCounts{}, stateCounts{}
	var rows []reportRow
	for _, n := range nodes {
		presence[n.Presence]++
		if n.Readiness != "" {
			resources[n.Readiness]++
		}
		item := row(n.ID, n.Role, n.State)
		if mode == fullReport {
			leader := ""
			if n.Leader {
				leader = "yes"
			}
			gpus, vram, ram, running := "", "", "", ""
			if n.State == "ready" {
				gpus, vram, ram = fmt.Sprint(n.GPUs), n.VRAM.String(), n.RAM.String()
			}
			if n.State == "ready" || n.State == "unavailable" {
				running = fmt.Sprint(n.Running)
			}
			item.cells = []string{n.ID, n.Role, n.Presence, n.Readiness, leader, gpus, vram, ram, running}
			item.note = n.Reason
		}
		rows = append(rows, item)
	}
	if mode == shortReport {
		r.table([]string{"Node", "Role", "State"}, rows, false)
		return
	}
	title := counted(len(rows), "node")
	if mode == fullReport {
		title = fmt.Sprintf("Nodes (%d)", len(rows))
	}
	if len(presence) > 0 {
		title += "  " + presence.format(nil)
	}
	if len(resources) > 0 {
		title += " · " + resources.format(nil)
	}
	r.heading(title)
	if mode == statReport {
		return
	}
	r.inventory([]string{"Node", "Role", "Presence", "Resources", "Leader", "GPUs", "VRAM", "Host RAM", "Running"}, rows, 1)
	if len(rows) == 0 {
		r.line(2, "", "No matching nodes.")
	} else {
		r.hint("use \"gdac node inspect <id>\" for devices, jobs and settings")
	}
}

type nodeDetail struct {
	nodeRow
	Access cluster.Access `json:"access,omitempty"`
	*control.Facts
	Plan *scheduler.NodePlan `json:"preview,omitempty"`
	Jobs []string            `json:"jobs"`
}

func (d *dashboard) nodeDetail(id string) (nodeDetail, error) {
	for _, row := range d.nodeRows(nodeQuery{}) {
		if row.ID != id {
			continue
		}
		n := nodeDetail{nodeRow: row, Access: d.members[id].Access, Jobs: []string{}}
		if v, ok := d.view.Fleet[id]; ok {
			n.Facts = &v
		}
		if plan, ok := d.view.Plan.Nodes[id]; ok {
			n.Plan = &plan
		}
		for key, j := range d.view.Jobs {
			if a := j.Latest(); a != nil && a.Node == id && (j.Allocation != nil || !a.Settled()) {
				n.Jobs = append(n.Jobs, key)
			}
		}
		slices.Sort(n.Jobs)
		return n, nil
	}
	return nodeDetail{}, fmt.Errorf("unknown node %q. See gdac network list", id)
}

func (r *report) node(st api.Status, n nodeDetail) {
	info := func(r *report) {
		r.heading("Node " + n.ID)
		var seen string
		if n.LastSeenAt > 0 {
			seen = time.UnixMilli(n.LastSeenAt).Format(time.RFC3339)
		}
		r.fields([2]string{"Role", n.Role}, [2]string{"Access", string(n.Access)}, [2]string{"Presence", n.Presence}, [2]string{"Readiness", n.Readiness}, [2]string{"Last seen", seen}, [2]string{"Leader", yes(n.Leader)}, [2]string{"Endpoint", n.Endpoint}, [2]string{"Reason", n.Reason})
	}
	hasFacts := n.Facts != nil && (n.State == "ready" || n.State == "unavailable")
	if r.width > 0 && hasFacts && n.Policy != nil {
		r.sections(info, func(r *report) {
			r.heading("Settings")
			labels := strings.Join(n.Hardware.Labels, ", ")
			if labels == "" {
				labels = "none"
			}
			r.fields([2]string{"Sharing", onOff(n.Hardware.Concurrent)}, [2]string{"Backfill", onOff(n.Hardware.Backfill)}, [2]string{"Auto-transfer", onOff(!n.DeclineAuto)}, [2]string{"Labels", labels})
			if n.Policy != nil {
				r.fields([2]string{"CPU-only limit", fmt.Sprint(n.Hardware.CPULimit())}, [2]string{"Parallel prep", fmt.Sprint(n.Policy.Parallel())}, [2]string{"Lookahead", fmt.Sprint(n.Policy.Lookahead())}, [2]string{"Auto GC", onOff(n.Policy.AutomaticGC())}, [2]string{"Retention", n.Policy.Retention().String()})
			}
		})
	} else {
		info(r)
	}
	if hasFacts {
		if len(n.Runtimes) > 0 {
			r.heading("Runtimes")
			for _, kind := range runcheck.Names() {
				if v, ok := n.Runtimes[kind]; ok {
					r.fields([2]string{kind, runtimeLabel(v)})
				}
			}
		}
		h := n.Hardware
		var sample, usedRAM, peakRAM string
		if n.SampledAt > 0 {
			sample = time.UnixMilli(n.SampledAt).Format(time.RFC3339)
		}
		if h.External.VRAM != nil && h.Unavailable == "" {
			usedRAM = h.External.RAM.String()
		}
		if n.Plan != nil {
			peakRAM = n.Plan.Peak.RAM.String()
		}
		fmt.Fprintln(r)
		r.heading("Resources")
		r.fields([2]string{"Sample", sample}, [2]string{"Host RAM", h.RAM.String()}, [2]string{"Used RAM", usedRAM}, [2]string{"Peak RAM", peakRAM})
		var rows []reportRow
		for i, g := range h.GPUs {
			var used, peak, load string
			if amount, ok := h.External.VRAM[g.UUID]; ok && h.Unavailable == "" {
				used = amount.String()
			}
			if n.Plan != nil {
				peak = n.Plan.Peak.VRAM[g.UUID].String()
			}
			if g.Utilization != nil && h.Unavailable == "" {
				load = usage(g)
			}
			item := row(fmt.Sprint(i), g.Name, g.Model, g.VRAM.String(), used, peak, load)
			if r.width == 0 {
				item.note = g.UUID
			} else {
				item.cells = append(item.cells, g.UUID)
			}
			rows = append(rows, item)
		}
		columns := []string{"GPU", "Name", "Model", "VRAM", "Used", "Peak", "Load"}
		if r.width > 0 {
			columns = append(columns, "UUID")
		}
		r.table(columns, rows, true)
		if r.width == 0 && n.Policy != nil {
			fmt.Fprintln(r)
			r.heading("Settings")
			fmt.Fprintf(r, "  Sharing %s  Backfill %s  Auto-transfer %s  Labels [%s]\n", onOff(h.Concurrent), onOff(h.Backfill), onOff(!n.DeclineAuto), safeText(strings.Join(h.Labels, ", ")))
			if n.Policy != nil {
				fmt.Fprintf(r, "  CPU-only limit %d  Parallel prep %d  Lookahead %d  Auto GC %s  Retention %s\n", h.CPULimit(), n.Policy.Parallel(), n.Policy.Lookahead(), onOff(n.Policy.AutomaticGC()), n.Policy.Retention())
			}
		}
	}
	if len(n.Jobs) > 0 {
		fmt.Fprintln(r)
		r.heading("Assigned jobs")
		var rows []reportRow
		for _, id := range n.Jobs {
			j := st.Jobs[id]
			_, state, _ := jobLine(st, j)
			rows = append(rows, row(shortID(st.Jobs, id), j.Spec.Name, state, strings.Join(j.Latest().GPUs, ", ")))
		}
		r.table([]string{"Job", "Name", "State", "Devices"}, rows, true)
	}
	if st.Access == cluster.Operator || st.Access == cluster.Admin {
		fmt.Fprintln(r)
		r.line(0, "", "Package roots: gdac node roots list --node "+n.ID)
		r.line(0, "", "Managed storage: gdac node storage "+n.ID)
	}
}
