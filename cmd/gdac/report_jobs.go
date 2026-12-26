package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/scheduler"
)

type stateCounts map[string]int

func (counts stateCounts) format(r *report) string {
	var parts []string
	for _, state := range slices.Sorted(maps.Keys(counts)) {
		label := fmt.Sprintf("%d %s", counts[state], safeText(state))
		if r != nil {
			label = r.style(stateInk(state), label)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
}

func (r *report) jobs(st api.Status, mode reportMode) {
	gpus := 0
	for _, n := range st.Fleet {
		gpus += len(n.Hardware.GPUs)
	}
	nodes, cards := counted(len(st.Fleet), "node"), counted(gpus, "GPU")
	states := stateCounts{}
	if mode == statReport {
		for _, j := range st.Jobs {
			_, state, _ := jobLine(st, j)
			states[state]++
		}
		totals := r.style("1", nodes+", "+cards) + " · " + r.style("1", counted(len(st.Jobs), "job"))
		if len(states) > 0 {
			totals += " · " + states.format(r)
		}
		fmt.Fprintln(r, totals)
		return
	}
	ids := slices.Sorted(maps.Keys(st.Jobs))
	slices.SortStableFunc(ids, func(x, y string) int {
		a, b := st.Jobs[x], st.Jobs[y]
		if (a.Result == "") != (b.Result == "") {
			if a.Result == "" {
				return -1
			}
			return 1
		}
		return a.Rank.Compare(b.Rank)
	})
	var rows []reportRow
	for _, id := range ids {
		j := st.Jobs[id]
		node, state, why := jobLine(st, j)
		states[state]++
		if node == "-" && j.Latest() == nil {
			node = ""
		}
		item := row(shortID(st.Jobs, id), j.Spec.Name, state, node)
		if mode == fullReport {
			p := progress(st, j)
			if p == "unknown" {
				p = ""
			}
			item.cells = append(item.cells, priority(j.Priority), p)
			item.note = why
		}
		rows = append(rows, item)
	}
	if mode == shortReport {
		r.table([]string{"Job", "Name", "State", "Node"}, rows, false)
		return
	}
	if st.Leader == "" {
		r.line(0, "33", "Waiting for a scheduler")
	} else {
		r.line(0, "", fmt.Sprintf("Scheduler on %s (term %d)", st.Leader, st.Term))
	}
	fmt.Fprintln(r)
	r.heading("Resources  " + nodes + ", " + cards)
	var devices []reportRow
	for _, id := range slices.Sorted(maps.Keys(st.Fleet)) {
		hw := st.Fleet[id].Hardware
		node, ram := id, hw.RAM.String()
		if hw.RAM <= 0 {
			ram = ""
		}
		reason := hw.Unavailable
		if len(hw.GPUs) == 0 {
			devices = append(devices, reportRow{[]string{id, ram, "", "", "", "", ""}, reason})
		}
		for i, g := range hw.GPUs {
			planned, load := "", ""
			if p, ok := st.Plan.Nodes[id]; ok {
				planned = p.Peak.VRAM[g.UUID].String()
			}
			if g.Utilization != nil {
				load = usage(g)
			}
			card := cmp.Or(g.Name, fmt.Sprintf("GPU %d", i))
			if g.Model == "simulated" {
				card = cmp.Or(g.UUID, card)
			}
			devices = append(devices, reportRow{[]string{node, ram, card, g.Model, g.VRAM.String(), planned, load}, reason})
			reason = ""
		}
	}
	r.table([]string{"Node", "Host RAM", "GPU", "Model", "VRAM", "Planned", "Load"}, devices, true)
	fmt.Fprintln(r)
	title := fmt.Sprintf("Jobs (%d)", len(rows))
	summary := states.format(nil)
	if len(rows) == 0 || r.width > 0 && len(title)+2+len(summary) > r.width {
		r.heading(title)
		if summary != "" {
			r.line(2, "", summary)
		}
	} else {
		fmt.Fprintln(r, r.style("1", title)+"  "+states.format(r))
	}
	if len(rows) == 0 {
		r.hint(`use "gdac new" to create a job`)
		return
	}
	r.table([]string{"Job", "Name", "State", "Node", "Priority", "Progress"}, rows, true)
	r.hint(`use "gdac status <job>" for details`)
}

func (r *report) job(st api.Status, j *control.Job) {
	node, state, why := jobLine(st, j)
	fields := describeSpec(j.Spec)
	p := progress(st, j)
	if p == "unknown" {
		p = ""
	}
	r.heading("Job " + j.Spec.Name)
	r.fields([2]string{"ID", j.ID}, [2]string{"State", state}, [2]string{"Reason", why},
		[2]string{"Node", node}, [2]string{"Priority", priority(j.Priority)}, [2]string{"Attempts", fmt.Sprint(len(j.Attempts))}, [2]string{"Progress", p})
	fmt.Fprintln(r)
	r.heading("Requirements")
	r.fields([2]string{"GPUs", fields.count}, [2]string{"VRAM/GPU", fields.vram}, [2]string{"Host RAM", fields.ram}, [2]string{"Environment", fields.environment})
	if j.Latest() != nil {
		fmt.Fprintln(r)
		r.hint(fmt.Sprintf(`use "gdac logs %s" for command output`, shortID(st.Jobs, j.ID)))
	}
}

func (r *report) templates(home string, names []string, mode reportMode) {
	if mode == statReport {
		r.heading(counted(len(names), "template"))
		return
	}
	if mode == shortReport {
		for _, name := range names {
			fmt.Fprintln(r, name)
		}
		return
	}
	r.heading("Local templates")
	if len(names) == 0 {
		r.line(2, "", "No templates yet.")
		r.hint(`use "gdac template new <name>" to create one`)
		return
	}
	var rows []reportRow
	for _, name := range names {
		fields, err := readTemplateSummary(home, name)
		if err != nil {
			rows = append(rows, reportRow{[]string{name, "Invalid", "", "", "", "", ""}, err.Error()})
			continue
		}
		rows = append(rows, row(name, fields.job, fields.count, fields.vram, fields.ram, fields.priority, fields.environment))
	}
	r.table([]string{"Template", "Job name", "GPUs", "VRAM/GPU", "Host RAM", "Priority", "Environment"}, rows, true)
	r.hint(fmt.Sprintf(`use "gdac new %s" to edit a copy`, names[0]))
}

func (r *report) network(nodes map[string]cluster.Participant, mode reportMode) {
	phases := stateCounts{}
	var rows []reportRow
	for _, id := range slices.Sorted(maps.Keys(nodes)) {
		n := nodes[id]
		phases[n.Phase]++
		item := row(id, string(n.Kind()), n.Phase)
		if mode == fullReport {
			item.cells = append(item.cells, n.API)
		}
		rows = append(rows, item)
	}
	if mode == statReport {
		s := r.style("1", counted(len(nodes), "member"))
		if len(phases) > 0 {
			s += " · " + phases.format(r)
		}
		fmt.Fprintln(r, s)
		return
	}
	if mode == shortReport {
		r.table([]string{"Node", "Role", "State"}, rows, false)
		return
	}
	r.heading("Network members")
	r.table([]string{"Node", "Role", "State", "API endpoint"}, rows, true)
	r.hint(`use "gdac status" to see current resources and jobs`)
}

func (r *report) action(a control.Action, j *control.Job) {
	verb := map[string]string{
		"submit": "Submitted", "rename": "Renamed", "policy": "Updated settings for",
		"pause": "Requested pause for", "resume": "Requested resume for",
		"cancel": "Requested cancellation of", "kill": "Requested force stop for",
		"retry": "Requested preparation for", "retry-cancel": "Retried cancellation of",
	}[a.Kind]
	r.heading(verb + " " + j.Spec.Name)
	fields := [][2]string{{"ID", j.ID}, {"State", j.Status()}}
	if a.Priority != nil {
		fields = append(fields, [2]string{"Priority", priority(j.Priority)})
	}
	if a.Preemptible != nil {
		fields = append(fields, [2]string{"Preemptible", onOff(*a.Preemptible)})
	}
	if a.CanPreempt != nil {
		fields = append(fields, [2]string{"Can preempt", onOff(*a.CanPreempt)})
	}
	r.fields(fields...)
	if j.Intent == control.Cancel && j.Suspended() {
		r.line(2, "33", "Cancellation requires resuming on the original device. The job is still open.")
	}
	if a.Kind == "submit" {
		r.hint(fmt.Sprintf(`use "gdac status %s" to follow this job`, j.ID))
	}
}

func (r *report) plan(plan scheduler.Plan) {
	r.line(0, "33", "Simulation only. No jobs will run.")
	fmt.Fprintln(r)
	r.heading("Dispatches")
	if len(plan.Dispatches) == 0 {
		r.line(2, "", "No jobs ready to start or resume.")
	}
	for _, d := range plan.Dispatches {
		for _, victim := range slices.Sorted(maps.Keys(d.Interrupts)) {
			r.line(2, "33", fmt.Sprintf("Interrupt %s (attempt %s) for %s", victim, d.Interrupts[victim], d.Job))
		}
		action := "Start"
		if d.Resume {
			action = "Resume"
		}
		r.line(2, "32", fmt.Sprintf("%s %s on %s [%s]", action, d.Job, d.Node, strings.Join(d.GPUs, ", ")))
	}
	if len(plan.Waiting) > 0 {
		fmt.Fprintln(r)
		r.heading("Waiting")
		for _, id := range slices.Sorted(maps.Keys(plan.Waiting)) {
			r.line(2, "", id+"  "+plan.Waiting[id])
		}
	}
	if len(plan.Nodes) > 0 {
		fmt.Fprintln(r)
		r.heading("Peak commitments")
		var rows []reportRow
		for _, id := range slices.Sorted(maps.Keys(plan.Nodes)) {
			n := plan.Nodes[id]
			var cards []string
			for _, gpu := range slices.Sorted(maps.Keys(n.Peak.VRAM)) {
				cards = append(cards, fmt.Sprintf("%s %s", gpu, n.Peak.VRAM[gpu]))
			}
			item := row(id, n.Peak.RAM.String(), strings.Join(cards, ", "))
			if n.Blocked != "" {
				item.note = "Blocked: " + n.Blocked
			}
			rows = append(rows, item)
		}
		r.table([]string{"Node", "Host RAM", "GPU commitments"}, rows, true)
	}
}
