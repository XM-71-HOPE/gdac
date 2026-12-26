package main

import (
	"strings"
	"unicode"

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
	viewLogs
	retryPrep
	retryCancel
)

var jobOptions = [...]struct{ section, label, key, help string }{
	editPriority: {"Scheduling", "Priority", "+", "Set an integer, min or max"},
	editPreempt:  {"", "Can preempt", "", "May interrupt lower-priority jobs"},
	editYield:    {"", "Preemptible", "", "May yield to higher-priority jobs"},
	pauseJob:     {"Lifecycle", "Pause", "p", "Hold this job until you resume it"},
	resumeJob:    {"", "Resume", "r", "Return this job to scheduling"},
	cancelJob:    {"", "Cancel", "c", "Close this job without completing it"},
	forceStop:    {"", "Force stop", "", "Stop without saving progress"},
	renameJob:    {"Management", "Rename", "", "Change the name and keep the same ID"},
	viewLogs:     {"", "View logs", "", "Read output from a command"},
	retryPrep:    {"", "Retry preparation", "", "Retry rejected environments"},
	retryCancel:  {"", "Retry cancel", "", "Run the failed cancellation command again"},
}

// Pin the full ID. Sorting, renaming and filtering can all change which
// job is under the list cursor while this panel is open.
type jobMenu struct {
	id        string
	selected  actionKey
	editing   bool
	text      []rune
	err       string
	attempt   string
	suspended bool
	log       *logView
}

func (d *dashboard) openActions() {
	j := d.view.Jobs[d.selected]
	if j == nil {
		return
	}
	d.menu = &jobMenu{id: d.selected}
	d.notice = ""
	if j.Result != "" {
		d.menu.selected = viewLogs
	}
}

// These hints describe a snapshot. The server still validates every action.
func (d *dashboard) disabled(j *control.Job, option actionKey) string {
	if j == nil {
		return "Job no longer available"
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
				return "No manual pause"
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
			return "No rejected preparations"
		}
	case retryCancel:
		if j.Intent != control.Cancel || a == nil || !a.StopFailed || a.Stop() == nil || a.Stop().Reason != "cancel" || a.Main.Phase != control.Running || a.Uncertain != "" || a.Kill {
			return "No failed cancellation to retry"
		}
	}
	return ""
}

func actionValue(j *control.Job, option actionKey) string {
	onOff := func(enabled bool) string {
		if enabled {
			return "On"
		}
		return "Off"
	}
	switch option {
	case editPriority:
		return priority(j.Priority)
	case editPreempt:
		return onOff(domain.Enabled(j.Spec.CanPreempt))
	case editYield:
		return onOff(domain.Enabled(j.Spec.Preemptible) && j.Spec.Commands.Interrupt != "" && j.Spec.Commands.Resume != "")
	}
	return ""
}

func (d *dashboard) menuInput(k rune) *control.Action {
	m := d.menu
	if m.log != nil {
		m.logInput(k)
		return nil
	}
	j := d.view.Jobs[m.id]
	if m.editing {
		switch k {
		case 27:
			m.editing = false
			m.err = ""
		case 127, 8:
			if len(m.text) > 0 {
				m.text = m.text[:len(m.text)-1]
			}
			m.err = ""
		case '\r', '\n':
			return d.chooseAction(j)
		default:
			if k >= 0 && !unicode.IsControl(k) && len(m.text) < 2048 {
				m.text = append(m.text, k)
				m.err = ""
			}
		}
		return nil
	}
	m.err = ""
	d.notice = ""
	switch k {
	case 27, 'q', 'h', keyLeft:
		d.menu = nil
	case keyUp, 'k':
		m.selected = max(0, m.selected-1)
	case keyDown, 'j':
		m.selected = min(actionKey(len(jobOptions)-1), m.selected+1)
	case keyHome:
		m.selected = 0
	case keyEnd:
		m.selected = actionKey(len(jobOptions) - 1)
	case '\r', '\n':
		return d.chooseAction(j)
	case '+', 'p', 'r', 'c':
		for i, o := range jobOptions {
			if o.key == string(k) {
				m.selected = actionKey(i)
				return d.chooseAction(j)
			}
		}
	}
	return nil
}

func (d *dashboard) chooseAction(j *control.Job) *control.Action {
	m := d.menu
	if d.busy {
		return nil
	}
	if reason := d.disabled(j, m.selected); reason != "" {
		m.err = reason
		m.editing = false
		return nil
	}
	a := &control.Action{Job: m.id, RequestID: config.ID()}
	switch m.selected {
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
			m.editing, m.text, m.attempt, m.suspended = true, nil, attempt, j.Suspended()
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

func (m *jobMenu) confirmWord() string {
	if m.selected == forceStop {
		return "kill"
	}
	return "yes"
}

func (m *jobMenu) question() string {
	switch m.selected {
	case editPriority:
		return "Priority"
	case renameJob:
		return "Name"
	case forceStop:
		return "Stop! Type kill"
	case retryCancel:
		return "Retry? Type yes"
	default:
		return "Cancel? Type yes"
	}
}

// Center a bounded panel without painting over the user's terminal colors.
func centerPanel(rows []string, width, height, w int) string {
	gap := strings.Repeat(" ", width)
	left := strings.Repeat(" ", (width-w)/2)
	right := strings.Repeat(" ", width-w-len(left))
	lines := make([]string, height)
	for i := range lines {
		lines[i] = gap
	}
	for i, row := range rows {
		lines[(height-len(rows))/2+i] = left + row + right
	}
	return strings.Join(lines, "\r\n")
}

func (d *dashboard) actionFrame(width, height int) string {
	m := d.menu
	j := d.view.Jobs[m.id]
	if m.log != nil {
		return d.logFrame(width, height)
	}
	w := min(width, 94)
	inner := w - 4
	wide := inner >= 65
	state, name := "missing", m.id
	if j != nil {
		_, state, _ = jobLine(d.view, j)
		name = j.Spec.Name
	}
	title := "Job actions"
	if inner >= 30 && name != m.id {
		title += "  ·  " + shortID(d.view.Jobs, m.id)
	}
	head := d.paint(teal, cell(name, inner))
	if inner >= 30 {
		head = d.paint(teal, cell(name, inner-15)) + d.paint(jobStyle(state), rightCell(state, 15))
	}
	rows := []string{head}
	var list []string
	cursor := 0
	for i, o := range jobOptions {
		key := actionKey(i)
		if o.section != "" {
			list = append(list, d.paint(columnHead, o.section+" "+strings.Repeat("─", inner-len(o.section)-1)))
		}
		reason := d.disabled(j, key)
		help := o.help
		style := ""
		if key == forceStop {
			style = coral
		}
		value := ""
		if j != nil {
			value = actionValue(j, key)
		}
		if reason != "" {
			style, help = dim, reason
			if value == "" {
				value = "—"
			}
		}
		prefix := "  "
		if key == m.selected {
			cursor = len(list)
			prefix = "› "
			style = highlight
		}
		var row string
		if wide {
			row = prefix + cell(o.label, 21) + cell(o.key, 3) + rightCell(value, 9) + "   " + cell(help, inner-38)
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
	help, style := jobOptions[m.selected].help, dim
	switch {
	case d.busy:
		help, style = "Sending request…", teal
	case m.err != "":
		help, style = m.err, amber
	case d.notice != "":
		help, style = d.notice, teal
	case d.disabled(j, m.selected) != "":
		help, style = d.disabled(j, m.selected), amber
	case m.selected == cancelJob && j.Suspended():
		help, style = "Resumes on the original GPU first.", amber
	case m.selected == forceStop:
		help, style = "Unsaved work may be lost.", coral
	case m.selected == editPreempt || m.selected == editYield:
		change := "enable"
		if actionValue(j, m.selected) == "On" {
			change = "disable"
		}
		if wide {
			help = "Press Enter to " + change + " this permission."
		} else {
			help = "Enter to " + change + ". " + help + "."
		}
	case wide && m.selected == editPriority && !m.editing:
		help = "Higher values run first. Ties keep their original queue order."
	}
	if m.editing {
		label := m.question() + " > "
		room := inner - len(label) - 1
		if room < 4 {
			label = "Type " + m.confirmWord() + "> "
			room = inner - len(label) - 1
		}
		text := inputTail(string(m.text), room)
		rows = append(rows, d.paint(bright, cell(label+text+"▏", inner)))
		hintRows--
	}
	for _, line := range actionHint(help, inner, hintRows) {
		rows = append(rows, d.paint(style, cell(line, inner)))
	}
	footer := "↑↓ select   Enter choose   Esc back"
	if inner < 36 {
		footer = "↑↓  Enter  Esc back"
	}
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
	return centerPanel(d.panel(w, title, "", rows, memoryGroup{}), width, height, w)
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
