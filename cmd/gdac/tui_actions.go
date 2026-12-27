package main

import (
	"strings"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"github.com/rivo/uniseg"
)

type actionKey int

const (
	editPriority actionKey = iota
	editPreempt
	editYield
	pauseJob
	resumeJob
	cancelJob
	forceStop
	renameJob
	editDescription
	viewLogs
	retryPrep
	retryCancel
	runAgain
	duplicateJob
	saveJobTemplate
)

// The row describes the setting or outcome. Input syntax belongs to the
// editor, and the footer describes what the keys do.
var jobOptions = [...]struct{ section, label, key, summary, detail string }{
	editPriority:    {"Scheduling", "Priority", "+", "Higher values take precedence", "Ties follow the original queue order."},
	editPreempt:     {"", "Can preempt", "", "May interrupt lower-priority jobs", "GDAC looks for free resources before interrupting another job."},
	editYield:       {"", "Preemptible", "", "May yield to higher-priority jobs", "This setting only affects future interruptions."},
	pauseJob:        {"Lifecycle", "Pause", "p", "The job waits until you resume it", "The job keeps its place in the queue but releases its resources."},
	resumeJob:       {"", "Resume", "r", "The job rejoins the queue", "The job competes for resources at its current priority."},
	cancelJob:       {"", "Cancel", "c", "Cancellation cannot be undone", "A canceled job cannot resume."},
	forceStop:       {"", "Force stop", "", "GDAC skips the interrupt script", "Unsaved work may be lost."},
	renameJob:       {"Management", "Rename", "", "The job ID stays the same", "Existing dependencies still refer to this job."},
	editDescription: {"", "Description", "d", "Searchable notes for operators", "The local editor opens a plain text copy. Review the changes before saving."},
	viewLogs:        {"", "View logs", "", "Command output by attempt", "Logs open on the latest attempt's main command."},
	retryPrep:       {"", "Retry preparation", "", "Nodes can retry failed setup", "Nodes where setup failed become eligible again."},
	retryCancel:     {"", "Retry cancel", "", "The interrupt script runs again", "Some files may have changed."},
	runAgain:        {"Reuse", "Run again", "", "Preview a new job with these settings", "If the original job is still open, the new job needs a different name."},
	duplicateJob:    {"", "Duplicate and edit", "", "An editable copy of this job", "Changes apply only to the new draft."},
	saveJobTemplate: {"", "Save as template", "", "A local copy of this job definition", "The template includes the current priority and bound dependencies."},
}

// Pin the full ID. Sorting, renaming and filtering can all change which
// job is under the list cursor while this panel is open.
type actionMenu struct {
	id       string
	selected actionKey
	editing  bool
	lineEditor
	err       string
	attempt   string
	suspended bool
	log       *logView
	nodeEdit  *control.NodeEdit
}

func (d *dashboard) openActions() {
	if d.tab == nodesTab {
		d.menu = &actionMenu{id: d.selected}
		d.notice = ""
		return
	}
	j := d.view.Jobs[d.selected]
	if j == nil {
		return
	}
	d.menu = &actionMenu{id: d.selected}
	d.notice = ""
	if j.Result != "" {
		d.menu.selected = viewLogs
	}
}

// These hints describe a snapshot. The server still validates every action.
func (d *dashboard) disabled(j *control.Job, option actionKey) string {
	if d.view.Access == cluster.Viewer {
		return readOnlyNotice
	}
	if j == nil {
		return "Job no longer available"
	}
	if option == runAgain || option == duplicateJob || option == saveJobTemplate {
		return ""
	}
	if d.offline != "" {
		return "Disconnected"
	}
	a := j.Latest()
	if option == viewLogs {
		if a == nil {
			return "No attempts yet"
		}
		return ""
	}
	if option == forceStop {
		switch {
		case a == nil || a.Released || a.AllDone():
			return "No active execution"
		case a.Kill:
			return "Stop already requested"
		}
		return ""
	}
	if j.Result != "" {
		return "Job has closed"
	}
	if a != nil && (a.Finalize != nil || a.OnFailure != nil) {
		return "Job is closing"
	}
	switch option {
	case editYield:
		if j.Spec.Commands.Interrupt == "" || j.Spec.Commands.Resume == "" {
			return "Needs interrupt and resume commands"
		}
	case pauseJob, resumeJob, cancelJob:
		if j.Intent == control.Cancel {
			return "Cancellation requested"
		}
		if option == resumeJob {
			if j.Intent != control.Pause {
				return "No pause requested"
			}
		} else {
			if option == pauseJob && j.Intent == control.Pause {
				return "Already paused"
			}
			if a != nil && !a.Main.Pending() && !a.Main.Done() && j.Spec.Commands.Interrupt == "" {
				return "No interrupt command"
			}
		}
	case retryPrep:
		if len(j.Rejected) == 0 {
			return "No failed setup to retry"
		}
	case retryCancel:
		if j.Intent != control.Cancel || a == nil || !a.StopFailed || a.Stop() == nil || a.Stop().Reason != "cancel" || a.Main.Phase != control.Running || a.Uncertain != "" || a.Kill {
			return "No failed cancellation to retry"
		}
	}
	return ""
}

func onOff(enabled bool) string {
	if enabled {
		return "On"
	}
	return "Off"
}

func toggleText(enabled bool, on, off string) (value, summary string) {
	if enabled {
		return onOff(enabled), on
	}
	return onOff(enabled), off
}

func jobOptionText(j *control.Job, option actionKey) (value, summary string) {
	if j == nil {
		return "", ""
	}
	summary = jobOptions[option].summary
	switch option {
	case editPriority:
		return priority(j.Priority), summary
	case editPreempt:
		return toggleText(domain.Enabled(j.Spec.CanPreempt), summary, "Cannot interrupt other jobs")
	case editYield:
		enabled := domain.Enabled(j.Spec.Preemptible) && j.Spec.Commands.Interrupt != "" && j.Spec.Commands.Resume != ""
		return toggleText(enabled, summary, "Protected from new preemptions")
	}
	return "", summary
}

func (d *dashboard) menuInput(k rune) *control.Action {
	m := d.menu
	if m.log != nil {
		m.logInput(k)
		return nil
	}
	if m.editing {
		switch k {
		case 27:
			m.editing = false
			m.nodeEdit = nil
			m.err = ""
		case '\r', '\n':
			return d.chooseAction()
		default:
			if m.edit(k) {
				m.err = ""
			}
		}
		return nil
	}
	m.err = ""
	d.notice = ""
	count := len(jobOptions)
	if d.tab == nodesTab {
		count = len(nodeOptions)
	}
	switch k {
	case 27, 'q', 'h', keyLeft:
		d.menu = nil
	case keyUp, 'k':
		m.selected = max(0, m.selected-1)
	case keyDown, 'j':
		m.selected = min(actionKey(count-1), m.selected+1)
	case keyHome:
		m.selected = 0
	case keyEnd:
		m.selected = actionKey(count - 1)
	case '\r', '\n':
		return d.chooseAction()
	case '+', 'p', 'r', 'c', 'd':
		if d.tab != jobsTab {
			return nil
		}
		for i, o := range jobOptions {
			if o.key == string(k) {
				m.selected = actionKey(i)
				return d.chooseAction()
			}
		}
	}
	return nil
}

func (d *dashboard) chooseAction() *control.Action {
	m := d.menu
	if d.busy {
		return nil
	}
	if d.tab == nodesTab {
		return d.chooseNodeAction()
	}
	j := d.view.Jobs[m.id]
	if reason := d.disabled(j, m.selected); reason != "" {
		m.err = reason
		m.editing = false
		return nil
	}
	a := &control.Action{Job: m.id, RequestID: config.ID()}
	switch m.selected {
	case editDescription:
		if err := d.openEditor("describe", m.id); err != nil {
			m.err = err.Error()
		}
		return nil
	case runAgain, duplicateJob, saveJobTemplate:
		data, err := jobTOML(j)
		if err != nil {
			m.err = err.Error()
			return nil
		}
		b := &draftView{jobDraft: &jobDraft{wantEdit: m.selected == duplicateJob}}
		b.load(data)
		if m.selected == saveJobTemplate {
			b.prompt = "save"
		}
		d.draft = b
		return nil
	case viewLogs:
		m.openLogs(j)
		return nil
	case editPreempt:
		enable := !domain.Enabled(j.Spec.CanPreempt)
		a.Kind, a.CanPreempt = "policy", &enable
	case editYield:
		enable := !domain.Enabled(j.Spec.Preemptible)
		a.Kind, a.Preemptible = "policy", &enable
	case pauseJob:
		a.Kind = "pause"
	case resumeJob:
		a.Kind = "resume"
	case retryPrep:
		a.Kind = "retry"
	default:
		attempt := ""
		if t := j.Latest(); t != nil {
			attempt = t.ID
		}
		if !m.editing {
			m.lineEditor = lineEditor{}
			m.editing, m.attempt, m.suspended = true, attempt, j.Suspended()
			return nil
		}
		value := string(m.text)
		switch m.selected {
		case editPriority:
			var p domain.Priority
			if err := p.UnmarshalText([]byte(value)); err != nil {
				m.err = "Use an integer, min or max"
				return nil
			}
			a.Kind, a.Priority = "policy", &p
		case renameJob:
			if !domain.ValidJobName(value) {
				m.err = "Invalid job name"
				return nil
			}
			a.Kind, a.Name = "rename", value
		case cancelJob, forceStop, retryCancel:
			if attempt != m.attempt || m.suspended != j.Suspended() {
				m.editing = false
				m.err = "Execution changed. Review and confirm again."
				return nil
			}
			if value != m.confirmWord() {
				m.err = "Type " + m.confirmWord() + " to confirm"
				return nil
			}
			a.Kind = map[actionKey]string{cancelJob: "cancel", forceStop: "kill", retryCancel: "retry-cancel"}[m.selected]
		default:
			return nil
		}
	}
	m.err, m.editing = "", false
	return a
}

func (m *actionMenu) confirmWord() string {
	if m.selected == forceStop {
		return "kill"
	}
	return "yes"
}

func (m *actionMenu) question() string {
	switch m.selected {
	case editPriority:
		return "Priority"
	case renameJob:
		return "Name"
	case forceStop:
		return "Stop? Type kill"
	case retryCancel:
		return "Retry? Type yes"
	default:
		return "Cancel? Type yes"
	}
}

// Composite before diffing terminal rows. Keep the live list and inspector
// in place around the menu, even while editing or resizing the terminal.
func (d *dashboard) overlayActions(lines []string, width int) {
	maxWidth, render := 92, d.actionPanel
	if d.tab == nodesTab {
		maxWidth, render = 72, d.nodeActionPanel
	}
	w := min(maxWidth, max(23, width*9/10))
	panel := render(w, max(10, len(lines)-4))
	d.overlayPanel(lines, panel, width, w)
}

func (d *dashboard) overlayPanel(lines, panel []string, width, w int) {
	top, left := (len(lines)-len(panel))/2, (width-w)/2
	// Leave one cell of air between clipped text and the two borders.
	gap := strings.Repeat(" ", min(1, left))
	for i, row := range panel {
		base := lines[top+i]
		lines[top+i] = d.rowCells(base, 0, left-len(gap)) + gap + row + gap + d.rowCells(base, left+w+len(gap), width)
	}
}

func (d *dashboard) actionPanel(w, height int) []string {
	m := d.menu
	j := d.view.Jobs[m.id]
	inner := w - 4
	wide := inner >= 67
	state, name := "missing", m.id
	if j != nil {
		_, state, _ = jobLine(d.view, j)
		name = j.Spec.Name
	}
	title := "Job actions"
	if inner >= 28 && name != m.id {
		title += "  ·  " + shortID(d.view.Jobs, m.id)
	}
	head := d.paint(teal, cell(name, inner))
	if inner >= 28 {
		head = d.paint(teal, cell(name, inner-15)) + d.paint(jobStyle(state), rightCell(state, 15))
	}
	rows := []string{head}
	var list []string
	help := jobOptions[m.selected].detail
	cursor := 0
	for i, o := range jobOptions {
		key := actionKey(i)
		if o.section != "" {
			list = append(list, d.paint(columnHead, o.section+" "+strings.Repeat("─", inner-len(o.section)-1)))
		}
		style := ""
		if key == forceStop {
			style = coral
		}
		value, summary := jobOptionText(j, key)
		if d.disabled(j, key) != "" {
			style = dim
			if value == "" {
				value = "—"
			}
		}
		prefix := "  "
		if key == m.selected {
			cursor = len(list)
			prefix = "› "
			style = highlight
			if !wide && !m.editing {
				help = summary
			}
		}
		var row string
		if wide {
			row = prefix + cell(o.label, 19) + cell(o.key, 2) + rightCell(value, 9) + "  " + cell(summary, inner-34)
		} else {
			space := min(9, max(4, inner-21))
			if value == "" {
				value = o.key
			}
			if inner < 25 && len(o.label) > inner-space-3 {
				space = 0
			}
			row = prefix + cell(o.label, inner-2-space) + rightCell(value, space)
		}
		list = append(list, d.paint(style, row))
	}
	// Reserve the same lines for hints, confirmations and errors at all times.
	hintRows := 2
	if inner < 40 {
		hintRows = 3
	}
	visible := min(len(list), height-2-len(rows)-hintRows-2)
	top := min(max(0, cursor-visible+2), len(list)-visible)
	rows = append(rows, list[top:top+visible]...)
	rows = append(rows, d.paint(edge, strings.Repeat("─", inner)))
	style := dim
	disabled := d.disabled(j, m.selected)
	switch {
	case d.busy:
		help, style = "Sending request…", teal
	case m.err != "":
		help, style = m.err, amber
	case d.notice != "":
		help, style = d.notice, teal
	case disabled != "":
		help, style = disabled, amber
	case m.editing && m.selected == editPriority:
		help = "Integer, min or max"
	case m.editing && m.selected == renameJob:
		help = "The new name should be unique among open jobs."
	case m.selected == cancelJob && j.Suspended():
		help, style = "Resumes on the original GPU first.", amber
	case m.selected == forceStop:
		help, style = jobOptions[forceStop].detail, coral
	}
	if m.editing {
		label := m.question() + " > "
		if inner-len(label) < 5 {
			label = "Type " + m.confirmWord() + "> "
		}
		rows = append(rows, d.paint(bright, label+m.visible(inner-len(label))))
		hintRows--
	}
	for _, line := range actionHint(help, inner, hintRows) {
		rows = append(rows, d.paint(style, cell(line, inner)))
	}
	verb := "choose"
	switch m.selected {
	case editPriority, renameJob, editDescription:
		verb = "edit"
	case editPreempt, editYield:
		verb = "toggle"
	case viewLogs:
		verb = "open"
	}
	footer := actionKeys(inner, verb, disabled == "")
	if m.editing {
		footer = "Enter save   Esc back"
		if m.selected == forceStop || m.selected == cancelJob || m.selected == retryCancel {
			footer = "Enter confirm   Esc back"
		}
		if len(footer) > inner {
			footer = "Enter OK  Esc back"
		}
	}
	rows = append(rows, d.paint(teal, cell(footer, inner)))
	return d.panel(w, title, "", rows, memoryGroup{})
}

func actionKeys(width int, verb string, enabled bool) string {
	key := ""
	if enabled {
		key = "Enter " + verb
	}
	if width >= 36 {
		return "↑↓ select   " + cell(key, 12) + "   Esc back"
	}
	if width >= 25 {
		return "↑↓  " + cell(key, 12) + " Esc back"
	}
	if !enabled {
		return "↑↓ select  Esc back"
	}
	return "↑↓  Enter  Esc back"
}

// Wrap the short hints at word boundaries. A single long identifier
// still goes through cell(), which clips it to the terminal width.
func actionHint(text string, width, height int) []string {
	lines := make([]string, height)
	i := 0
	for _, word := range strings.Fields(text) {
		if lines[i] != "" && uniseg.StringWidth(lines[i])+1+uniseg.StringWidth(word) > width && i < height-1 {
			i++
		}
		if lines[i] != "" {
			lines[i] += " "
		}
		lines[i] += word
	}
	return lines
}
