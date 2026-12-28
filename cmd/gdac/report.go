package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

// Reports for the terminal and command pane use the available width.
// Redirected reports have no color or width limit.
type report struct {
	io.Writer
	width int
	color bool
}

func terminalReport(out io.Writer) *report {
	if r, ok := out.(*report); ok {
		return r
	}
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return nil
	}
	width, _, _ := term.GetSize(int(f.Fd()))
	if width <= 0 {
		width = 80
	}
	return &report{out, width, os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"}
}

func (r *report) style(code, s string) string {
	if !r.color || code == "" || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func stateInk(state string) string {
	switch state {
	case "running", "succeeded", "active", "ready", "online", "done":
		return "32"
	case "failed", "offline", "unknown", "unavailable", "invalid", "removed":
		return "31"
	case "paused", "preempted", "queued", "invited", "interrupting", "cancelling", "pending", "unconfirmed":
		return "33"
	}
	return ""
}

func counted(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (r *report) line(indent int, code, text string) {
	pad := strings.Repeat(" ", indent)
	text = safeText(text)
	if r.width <= 0 || uniseg.StringWidth(text)+indent <= r.width {
		fmt.Fprintln(r, pad+r.style(code, text))
		return
	}
	for _, line := range commandRows(text, max(2, r.width-indent)) {
		fmt.Fprintln(r, pad+r.style(code, strings.TrimRight(line, " ")))
	}
}

func (r *report) hint(text string) {
	r.line(2, "2", "("+text+")")
}

func (r *report) startHint(dir string) {
	// A copied command must keep spaces and shell metacharacters in the path literal.
	quoted := "'" + strings.ReplaceAll(dir, "'", "'\\''") + "'"
	r.hint("use \"gdac start --dir " + quoted + "\" to connect")
}

func (r *report) heading(title string) {
	r.line(0, "1", title)
}

// Keep short acknowledgements on one line. Never clip an identifier or a path.
func (r *report) receipt(title string, fields ...[2]string) {
	line := r.style("1", safeText(title))
	for _, p := range fields {
		if p[1] == "" {
			continue
		}
		code := ""
		if p[0] == "State" {
			code = stateInk(p[1])
		}
		line += r.style("2", "  ·  "+p[0]+" ") + r.style(code, safeText(p[1]))
	}
	if r.width > 0 && reportWidth(line) > r.width {
		r.heading(title)
		r.fields(fields...)
		return
	}
	fmt.Fprintln(r, line)
}

var reportSGR = regexp.MustCompile("\x1b\\[[0-9;]*m")

func reportWidth(line string) int {
	return uniseg.StringWidth(reportSGR.ReplaceAllString(line, ""))
}

// Only put independent sections side by side when both fit in full.
func (r *report) sections(left, right func(*report)) {
	if r.width <= 0 {
		left(r)
		fmt.Fprintln(r)
		right(r)
		return
	}
	render := func(draw func(*report)) ([]string, int) {
		var b strings.Builder
		draw(&report{Writer: &b, width: r.width, color: r.color})
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		width := 0
		for _, line := range lines {
			width = max(width, reportWidth(line))
		}
		return lines, width
	}
	a, aw := render(left)
	b, bw := render(right)
	const gap = 6
	if aw+bw+gap > r.width {
		fmt.Fprintln(r, strings.Join(a, "\n")+"\n\n"+strings.Join(b, "\n"))
		return
	}
	for i := range max(len(a), len(b)) {
		var line string
		if i < len(a) {
			line = a[i]
		}
		if i < len(b) && b[i] != "" {
			line += strings.Repeat(" ", aw+gap-reportWidth(line)) + b[i]
		}
		fmt.Fprintln(r, line)
	}
}

type reportRow struct {
	cells []string
	note  string
}

func row(values ...string) reportRow { return reportRow{cells: values} }

// Keep the inventory contiguous. Use enough key columns to identify the
// affected row (a replica, for example, needs both a package and a node).
func (r *report) inventory(labels []string, rows []reportRow, keys int) {
	r.table(labels, rows, true)
	if r.width == 0 {
		return
	}
	var notes []reportRow
	for _, item := range rows {
		if item.note != "" {
			notes = append(notes, row(append(item.cells[:keys:keys], item.note)...))
		}
	}
	if len(notes) != 0 {
		fmt.Fprintln(r)
		r.heading("Diagnostics")
		r.table(append(labels[:keys:keys], "Reason"), notes, true)
	}
}

func (r *report) fields(pairs ...[2]string) {
	width := 0
	for _, p := range pairs {
		if p[1] != "" {
			width = max(width, len(p[0]))
		}
	}
	for _, p := range pairs {
		if p[1] == "" {
			continue
		}
		code := ""
		if p[0] == "State" || p[0] == "Presence" || p[0] == "Readiness" || p[0] == "Resources" {
			code = stateInk(p[1])
		}
		if r.width > 0 && width+4+uniseg.StringWidth(safeText(p[1])) > r.width {
			r.line(2, "2", p[0])
			r.line(4, code, p[1])
		} else {
			fmt.Fprintln(r, "  "+r.style("2", cell(p[0], width))+"  "+r.style(code, safeText(p[1])))
		}
	}
}

// Measure display cells before applying color. Omit wholly empty columns.
// Keep every field readable when a long name or a phone makes a table too wide.
func (r *report) table(labels []string, rows []reportRow, header bool) {
	widths := make([]int, len(labels))
	for _, row := range rows {
		for i, s := range row.cells {
			widths[i] = max(widths[i], uniseg.StringWidth(safeText(s)))
		}
	}
	total := 0
	for i, w := range widths {
		if w == 0 {
			continue
		}
		if header {
			widths[i] = max(w, len(labels[i]))
		}
		total += widths[i] + 2
	}
	// Long explanations wrap under their own column, leaving the job and
	// node columns clear for the next entry.
	last := len(labels) - 1
	if r.width > 0 && total > r.width && (labels[last] == "Reason" || labels[last] == "Result") {
		if available := r.width - total + widths[last]; available >= 16 {
			total, widths[last] = r.width, available
		}
	}
	if r.width > 0 && total > r.width {
		for n, item := range rows {
			if !header {
				r.line(2, "", strings.TrimSpace(strings.Join(item.cells, "  ")))
				continue
			}
			if n > 0 {
				fmt.Fprintln(r)
			}
			first := 0
			for first < last && widths[first] == 0 {
				first++
			}
			r.line(2, "1", item.cells[first])
			var fields [][2]string
			for i := first + 1; i < len(labels); i++ {
				fields = append(fields, [2]string{labels[i], item.cells[i]})
			}
			r.fields(fields...)
		}
		return
	}
	printRow := func(values []string, head bool) {
		var b strings.Builder
		for i, w := range widths {
			if w == 0 {
				continue
			}
			b.WriteString("  ")
			text := safeText(values[i])
			if text == "" {
				text = "—"
			}
			code := ""
			if head {
				code = "2"
			} else if labels[i] == "State" || labels[i] == "Presence" || labels[i] == "Resources" {
				code = stateInk(text)
			}
			if i == last && uniseg.StringWidth(text) > w {
				parts := commandRows(text, w)
				for j := range parts {
					parts[j] = strings.TrimRight(parts[j], " ")
				}
				b.WriteString(strings.Join(parts, "\n"+strings.Repeat(" ", total-w)))
				continue
			}
			gap := strings.Repeat(" ", max(0, w-uniseg.StringWidth(text)))
			switch labels[i] {
			case "GPUs", "RAM", "Host RAM", "VRAM", "VRAM/GPU", "Planned", "Load", "Priority", "Size", "Running", "Used", "Peak", "Used GiB", "Total GiB", "Plan peak GiB":
				b.WriteString(gap + r.style(code, text))
			default:
				b.WriteString(r.style(code, text) + gap)
			}
		}
		fmt.Fprintln(r, strings.TrimRight(b.String(), " "))
	}
	if header && len(rows) > 0 {
		printRow(labels, true)
	}
	for _, item := range rows {
		printRow(item.cells, false)
		// Redirected tables retain their existing inline notes.
		if r.width == 0 && item.note != "" {
			r.line(4, "", item.note)
		}
	}
}

type reportMode int

const (
	fullReport reportMode = iota
	shortReport
	statReport
)

func reportOptions(args []string, json bool) ([]string, reportMode, error) {
	switch args[0] {
	case "network", "status", "templates":
	default:
		return args, fullReport, nil
	}
	mode := fullReport
	if len(args) > 1 {
		switch args[1] {
		case "--short", "-s":
			mode = shortReport
		case "--shortstat":
			mode = statReport
		}
	}
	if mode == fullReport {
		return args, mode, nil
	}
	if len(args) != 2 || json {
		return nil, mode, fmt.Errorf("usage: gdac %s [--short | --shortstat]", publicName(args[0]))
	}
	return args[:1], mode, nil
}
