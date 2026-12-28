package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/domain"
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

// A long history should not require a full ResolveJob scan per line.
// Hidden IDs and open names can still make a displayed prefix ambiguous.
func listIDs(jobs map[string]*control.Job) func(string) string {
	uses := make(map[string]int, len(jobs))
	for id, j := range jobs {
		if len(id) == 32 || len(id) == 8 {
			uses[id[:8]]++
		}
		if j.Result == "" && len(j.Spec.Name) == 8 {
			uses[j.Spec.Name]++
		}
	}
	return func(id string) string {
		if len(id) == 32 && uses[id[:8]] == 1 {
			return id[:8]
		}
		return shortID(jobs, id)
	}
}

func (r *report) jobs(st api.Status, ids []string, mode reportMode) {
	states := stateCounts{}
	var label func(string) string
	if mode != statReport && len(ids) > 0 {
		label = listIDs(st.Jobs)
	}
	var rows []reportRow
	for _, id := range ids {
		j := st.Jobs[id]
		node, state, why := jobLine(st, j)
		states[state]++
		if mode == statReport {
			continue
		}
		if j.Latest() == nil {
			node = ""
		}
		item := row(label(id), j.Spec.Name, state, node)
		if mode == fullReport {
			p := progress(st, j)
			if p == "unknown" || j.Result != "" {
				p = ""
			}
			item.cells = append(item.cells, priority(j.Priority), p, closedTime(j, "2006-01-02 15:04"))
			item.note = why
		}
		rows = append(rows, item)
	}
	if mode == statReport {
		r.totals(counted(len(ids), "job"), states)
		return
	}
	if mode == shortReport {
		r.table([]string{"Job", "Name", "State", "Node"}, rows, false)
		return
	}
	r.totals(fmt.Sprintf("Jobs (%d)", len(rows)), states)
	if len(rows) == 0 {
		r.line(2, "", "No matching jobs.")
		r.hint(`use "gdac jobs --all" to see all jobs`)
		return
	}
	r.table([]string{"Job", "Name", "State", "Node", "Priority", "Progress", "Closed"}, rows, true)
	r.hint(`use "gdac job <id>" for details`)
}

func (r *report) description(text string) {
	if text == "" {
		return
	}
	fmt.Fprintln(r)
	r.heading("Description")
	for line := range strings.SplitSeq(text, "\n") {
		r.line(2, "", line)
	}
}

func jobAccess(scope domain.Exclusive) string {
	if scope == "" || scope == domain.Shared {
		return "shared"
	}
	return string(scope) + " exclusive"
}

func (r *report) job(st api.Status, j *control.Job) {
	node, state, why := jobLine(st, j)
	fields := describeSpec(j.Spec)
	p := progress(st, j)
	if p == "unknown" {
		p = ""
	}
	r.heading("Job " + j.Spec.Name)
	r.fields([2]string{"ID", j.ID}, [2]string{"State", state}, [2]string{"Closed", closedTime(j, "2006-01-02 15:04:05 MST")}, [2]string{"Reason", why},
		[2]string{"Node", node}, [2]string{"Priority", priority(j.Priority)}, [2]string{"Attempts", fmt.Sprint(len(j.Attempts))}, [2]string{"Progress", p})
	r.description(j.Spec.Description)
	fmt.Fprintln(r)
	r.heading("Requirements")
	r.fields([2]string{"GPUs", fields.count}, [2]string{"VRAM/GPU", fields.vram}, [2]string{"Host RAM", fields.ram}, [2]string{"Access", jobAccess(j.Spec.Requires.GPU.Exclusive)}, [2]string{"Environment", fields.environment})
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
			item.cells = append(item.cells, string(n.Access), n.API)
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
	r.table([]string{"Node", "Role", "State", "Access", "API endpoint"}, rows, true)
	r.hint(`use "gdac status" to see current resources and jobs`)
}

func (r *report) action(a control.Action, j *control.Job) {
	verb := map[string]string{
		"submit": "Submitted", "rename": "Renamed", "policy": "Updated settings for",
		"describe": "Updated description for",
		"pause":    "Requested pause for", "resume": "Requested resume for",
		"cancel": "Requested cancellation of", "kill": "Requested force stop for",
		"retry": "Requested preparation for", "retry-cancel": "Retried cancellation of",
	}[a.Kind]
	if a.Kind == "describe" && a.Description == "" {
		verb = "Cleared description for"
	}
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
		r.hint(fmt.Sprintf(`use "gdac job %s" to follow this job`, j.ID))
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
