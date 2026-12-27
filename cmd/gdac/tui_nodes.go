package main

import (
	"strings"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
)

const (
	nodeSharing actionKey = iota
	nodeBackfill
	nodeTransfer
	nodeLabels
)

var nodeOptions = [...]struct{ label, on, off, detail string }{
	nodeSharing:  {"Sharing", "Jobs can run together", "One job runs at a time", "A job with an exclusive GPU still gets that card to itself."},
	nodeBackfill: {"Backfill", "Smaller jobs can pass waiting jobs", "Waiting jobs have first claim", "Backfill can delay a job that needs the same GPU or host RAM."},
	nodeTransfer: {"Auto-transfer", "Accepts automatic package transfers", "Manual transfers only", "The job must also allow transfers via auto_transfer or --auto-transfer."},
	nodeLabels:   {"Labels", "", "", "Jobs can require or prefer these labels."},
}

func (d *dashboard) nodeReadOnly(id string) string {
	if d.view.Access == cluster.Viewer {
		return readOnlyNotice
	}
	if d.offline != "" {
		return "Disconnected"
	}
	switch role, _ := d.nodeStatus(id); role {
	case "entry":
		return "Entry nodes have no compute settings"
	case "voter":
		return "Voting-only nodes have no compute settings"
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
			m.setText(strings.Join(n.Hardware.Labels, ", "))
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
		rows = append(rows, d.paint(columnHead, "Settings "+strings.Repeat("─", inner-9)))
	}
	enabled := [...]bool{nodeSharing: f.Hardware.Concurrent, nodeBackfill: f.Hardware.Backfill, nodeTransfer: !f.DeclineAuto}
	help := nodeOptions[m.selected].detail
	switch {
	case m.selected == nodeSharing && !enabled[nodeSharing]:
		help = "This limit applies to the whole node, even if another GPU is free."
	case m.selected == nodeBackfill && !enabled[nodeBackfill]:
		help = "Later jobs can use other GPUs if enough host RAM remains."
	case m.selected == nodeTransfer && !enabled[nodeTransfer]:
		help = "Automatic transfers already in progress continue."
	}
	for i, opt := range nodeOptions {
		var value, summary string
		if actionKey(i) == nodeLabels {
			value = strings.Join(f.Hardware.Labels, ", ")
			if value == "" {
				value = "—"
			}
		} else {
			value, summary = toggleText(enabled[i], opt.on, opt.off)
		}
		prefix, style := "  ", ""
		if why != "" {
			style = dim
			if f.Session == "" || f.Policy == nil {
				value, summary = "—", ""
			}
		}
		if actionKey(i) == m.selected {
			prefix, style = "› ", highlight
			if inner < 59 && summary != "" {
				help = summary
			}
		}
		row := prefix + cell(opt.label, 14)
		switch {
		case actionKey(i) == nodeLabels && inner >= 59:
			row += "       " + cell(value, inner-23)
		case inner >= 59:
			row += rightCell(value, 4) + "   " + cell(summary, inner-23)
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
	verb := "toggle"
	if m.selected == nodeLabels {
		verb = "edit"
	}
	footer := actionKeys(inner, verb, why == "")
	hints := min(3, height-len(rows)-3)
	if inner >= 40 {
		hints = min(2, hints)
	}
	if m.editing {
		label := "Labels > "
		rows = append(rows, d.paint(bright, label+m.visible(inner-len(label))))
		hints--
		footer = "Enter save  Esc back"
		if inner < len(footer) {
			footer = "Enter OK  Esc back"
		}
		help = "Comma-separated. Ctrl+U clears all."
		if hints == 1 && inner < len(help) {
			help = "Ctrl+U clears input"
		}
	}
	style := dim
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
