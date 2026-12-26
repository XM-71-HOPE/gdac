package main

import (
	"strings"

	"gdac/internal/config"
	"gdac/internal/control"
)

const (
	nodeSharing actionKey = iota
	nodeBackfill
	nodeTransfer
	nodeLabels
)

var nodeOptions = [...]struct{ label, help string }{
	nodeSharing:  {"Sharing", "Allow jobs to run together on this node"},
	nodeBackfill: {"Backfill", "Let smaller jobs pass a waiting job"},
	nodeTransfer: {"Auto-transfer", "Accept new automatic package transfers"},
	nodeLabels:   {"Labels", "Match jobs by node labels"},
}

func (d *dashboard) nodeReadOnly(id string) string {
	if d.offline != "" {
		return "Disconnected"
	}
	if role, _ := d.nodeStatus(id); role == "entry" {
		return "Entry nodes have no compute settings"
	}
	f, ok := d.view.Fleet[id]
	if !ok || f.Session == "" {
		return "Node offline"
	}
	if f.Policy == nil {
		return "This daemon does not support node editing"
	}
	return ""
}

func (d *dashboard) chooseNodeAction() *control.Action {
	m := d.menu
	if why := d.nodeReadOnly(m.id); why != "" {
		m.err = why
		return nil
	}
	n := d.view.Fleet[m.id]
	e := &control.NodeEdit{ID: m.id, Session: n.Session}
	e.Revision = n.Policy.Revision
	switch m.selected {
	case nodeSharing:
		e.Concurrent = new(!n.Hardware.Concurrent)
	case nodeBackfill:
		e.Backfill = new(!n.Hardware.Backfill)
	case nodeTransfer:
		e.AcceptAutoTransfer = new(n.DeclineAuto)
	case nodeLabels:
		if !m.editing {
			m.editing, m.nodeEdit = true, e
			m.text = []rune(strings.Join(n.Hardware.Labels, ", "))
			return nil
		}
		m.editing = false
		if m.nodeEdit.Session != e.Session || m.nodeEdit.Revision != e.Revision {
			m.err = "Settings changed. Review labels and try again."
			return nil
		}
		e.Labels = parseNodeLabels(string(m.text))
		m.nodeEdit = nil
	}
	m.err = ""
	return &control.Action{Kind: "node-policy", RequestID: config.ID(), Node: e}
}

func (d *dashboard) nodeActionPanel(w, height int) []string {
	m := d.menu
	f := d.view.Fleet[m.id]
	_, state := d.nodeStatus(m.id)
	why := d.nodeReadOnly(m.id)
	inner := w - 4
	head := d.paint(teal, cell(m.id, inner))
	if inner >= 28 {
		head = d.paint(teal, cell(m.id, inner-13)) + d.paint(jobStyle(state), rightCell(state, 13))
	}
	rows := []string{head}
	if height >= 13 {
		rows = append(rows, d.paint(columnHead, "Scheduling "+strings.Repeat("─", inner-11)))
	}
	values := [...]string{onOff(f.Hardware.Concurrent), onOff(f.Hardware.Backfill), onOff(!f.DeclineAuto), strings.Join(f.Hardware.Labels, ", ")}
	if values[nodeLabels] == "" {
		values[nodeLabels] = "—"
	}
	for i, opt := range nodeOptions {
		prefix, style, value := "  ", "", values[i]
		if why != "" {
			style = dim
			if f.Session == "" || f.Policy == nil {
				value = "—"
			}
		}
		if actionKey(i) == m.selected {
			prefix, style = "› ", highlight
		}
		row := prefix + cell(opt.label, 14)
		switch {
		case actionKey(i) == nodeLabels && inner >= 59:
			row += "       " + cell(value, inner-23)
		case inner >= 59:
			row += rightCell(value, 4) + "   " + cell(opt.help, inner-23)
		case actionKey(i) == nodeLabels:
			row = prefix + cell(opt.label, 7) + rightCell(value, inner-9)
		default:
			row += rightCell(value, inner-16)
		}
		rows = append(rows, d.paint(style, row))
	}
	if height >= 11 {
		rows = append(rows, d.paint(edge, strings.Repeat("─", inner)))
	}
	help, style := nodeOptions[m.selected].help, dim
	footer := "↑↓ select   Enter change   Esc back"
	if inner < 36 {
		footer = "↑↓  Enter  Esc back"
	}
	hints := min(3, height-len(rows)-3)
	if inner >= 40 {
		hints = min(2, hints)
	}
	if m.editing {
		label := "Labels > "
		rows = append(rows, d.paint(bright, cell(label+inputTail(string(m.text), inner-len(label)-1)+"▏", inner)))
		hints--
		footer = "Enter save  Esc back"
		if inner < len(footer) {
			footer = "Enter OK  Esc back"
		}
		help = "Comma-separated. Ctrl+U clears all."
		if hints == 1 && inner < len(help) {
			help = "Ctrl+U clears all"
		}
	} else if m.selected == nodeLabels {
		help = "Enter to edit labels for job matching."
	} else if inner >= 59 {
		help = "Enter toggles this setting. Changes persist after restart."
	}
	switch {
	case d.busy:
		help, style = "Saving settings…", teal
	case m.err != "":
		help, style = m.err, amber
	case why != "":
		help, style = why, amber
	case d.notice != "":
		help, style = d.notice, teal
	}
	for _, s := range actionHint(help, inner, hints) {
		rows = append(rows, d.paint(style, cell(s, inner)))
	}
	rows = append(rows, d.paint(teal, cell(footer, inner)))
	return d.panel(w, "Node actions", "", rows, memoryGroup{})
}
