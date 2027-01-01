package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"gdac/internal/api"
	"gdac/internal/diagnostic"

	"github.com/rivo/uniseg"
)

// Split arguments without invoking a shell. An empty quoted argument is
// significant, for example when clearing a node's labels.
func splitWords(line string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote rune
	escaped, started := false, false
	flush := func() {
		if started {
			args = append(args, word.String())
			word.Reset()
			started = false
		}
	}
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, started = r, true
		case unicode.IsSpace(r):
			flush()
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if escaped {
		return nil, errors.New("unfinished escape")
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote")
	}
	flush()
	return args, nil
}

func commandArgs(line string) ([]string, error) {
	args, err := splitWords(line)
	if err != nil {
		return nil, err
	}
	if len(args) > 0 && args[0] == "gdac" {
		args = args[1:]
		if len(args) == 0 {
			return []string{"help"}, nil
		}
	}
	return args, nil
}

func operationConfirmation(rest []string) string {
	if len(rest) == 0 {
		return ""
	}
	switch rest[0] {
	case "kill", "cancel", "retry-cancel", "remove":
		if len(rest) == 2 {
			if rest[0] == "kill" {
				return "kill"
			}
			return "yes"
		}
	case "forget-node":
		return "forget"
	case "forget":
		if !slices.Contains(rest, "--dry-run") && (!slices.Contains(rest, "--broken") || slices.Contains(rest, "--apply")) {
			return "yes"
		}
	case "rm", "unlink":
		return "yes"
	case "template":
		if len(rest) == 3 && rest[1] == "rm" {
			return "yes"
		}
	case "leave", "stop", "access", "invite":
		return "yes"
	case "gc", "prune":
		if slices.Contains(rest, "--apply") {
			return "yes"
		}
	}
	return ""
}

// Limit the result even when the CLI streams an entire job log. Returning
// an error stops the log reader instead of downloading discarded chunks.
const commandLimit = 64 << 10

var errOutputLimit = errors.New("output truncated at 64 KiB")

type commandOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (w *commandOutput) Write(p []byte) (int, error) {
	remaining := commandLimit - w.buf.Len()
	if len(p) > remaining {
		w.truncated = true
		w.buf.Write(p[:remaining])
		return remaining, errOutputLimit
	}
	return w.buf.Write(p)
}

type commandResult struct {
	publish           []string
	output            string
	failed, truncated bool
}

func dashboardCommand(ctx context.Context, home, node string, args []string, width int) commandResult {
	var out commandOutput
	opts := commonOptions{dir: home, via: node, fromTUI: true}
	err := opts.run(ctx, args, nil, &report{Writer: &out, width: width})
	var preview *api.Publication
	if !opts.json && errors.As(err, &preview) {
		return commandResult{output: publicationText(preview), publish: append(slices.Clone(args), "--expected-digest", preview.Digest)}
	}
	failed := err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, errOutputLimit)
	if failed && !errors.Is(err, errNoMatch) && !errors.Is(err, errInconclusive) {
		out.buf.Reset()
		out.truncated = false
		if opts.json {
			writeDiagnostic(&out, err)
		} else {
			_, _ = io.WriteString(&out, err.Error())
		}
	}
	text := strings.ToValidUTF8(strings.TrimSuffix(out.buf.String(), "\n"), "�")
	if text == "" {
		text = "No output"
	}
	return commandResult{output: text, failed: failed, truncated: out.truncated}
}

type commandBar struct {
	lineEditor
	index           int
	draft           string
	scriptVerb      string // hide inline scripts in history and command headings
	hint            string
	confirm         string
	voter           string
	answer          lineEditor
	pending         []string
	running, hidden bool
	discard         bool
	result          *commandResult
	top, page       int
	wrapWidth       int
	rows            []string
}

func (d *dashboard) openCommand() {
	d.command = &commandBar{index: len(d.historyLines)}
}

func (d *dashboard) finishCommand(result commandResult) {
	if d.command.discard {
		d.command = nil
		return
	}
	d.command.running, d.command.result = false, &result
}

func (d *dashboard) commandInput(k rune) {
	b := d.command
	switch {
	case b.running:
		if k == 27 {
			b.hidden = true
		}
	case b.result != nil:
		if k == 'y' && b.result.publish != nil {
			b.pending, b.running = b.result.publish, true
			b.result, b.top, b.rows = nil, 0, nil
			return
		}
		switch k {
		case 27, 'q', 'h', '\r', '\n':
			d.command = nil
		case ':':
			d.openCommand()
		case 'e':
			b.result, b.top, b.rows = nil, 0, nil
		default:
			b.top = scrollOffset(k, b.top, b.page)
		}
	case k == 27:
		d.command = nil
	case k == '\r' || k == '\n':
		line := string(b.text)
		args, err := commandArgs(line)
		if err != nil {
			b.hint = err.Error()
			return
		}
		if len(args) == 0 {
			d.command = nil
			return
		}
		b.scriptVerb = ""
		if b.confirm == "" {
			var opts commonOptions
			rest, err := opts.parseCommand(args)
			if err != nil && diagnostic.Code(err, "") != "unknown_command" {
				if diagnostic.Code(err, "") == "retired_syntax" {
					b.result = &commandResult{output: err.Error(), failed: true}
					return
				}
				// An invalid global flag can hide the command from the
				// checks below. Leave it editable without recording it.
				b.hint = err.Error()
				return
			}
			if err == nil && len(rest) > 0 {
				if err := standaloneOnly(rest); err != nil {
					*b = commandBar{index: len(d.historyLines), hint: err.Error()}
					return
				}
				if (rest[0] == "submit" || rest[0] == "check") && slices.Contains(rest[1:], "--") {
					b.scriptVerb = rest[0]
				}
				if rest[0] == "invite" {
					var invite inviteOptions
					if err := invite.parse(rest[1:], io.Discard); err != nil {
						b.hint = err.Error()
						return
					}
					if invite.Machine.Kind().Votes() {
						if !invite.TrustVoter {
							b.hint = "--trust-voter required for full network control"
							return
						}
						b.voter, b.confirm, b.hint = invite.Machine.ID, "trust", ""
						return
					}
				}
			}
			b.confirm = operationConfirmation(rest)
			if b.confirm != "" {
				return
			}
		} else if string(b.answer.text) != b.confirm {
			b.answer.setText("")
			b.hint = "Confirmation did not match"
			return
		}
		if n := len(d.historyLines); b.scriptVerb == "" && (n == 0 || d.historyLines[n-1] != line) {
			d.historyLines = append(d.historyLines, line)
			if len(d.historyLines) > 50 {
				d.historyLines = d.historyLines[1:]
			}
		}
		b.index = len(d.historyLines)
		if b.confirm == "forget" && !slices.Contains(args, "--yes") {
			args = append(args, "--yes")
		}
		b.confirm, b.hint, b.voter, b.answer = "", "", "", lineEditor{}
		if editorCommand(args) && !helpFlag(args[len(args)-1]) {
			if err := d.openEditor(args...); err != nil {
				b.hint = err.Error()
			} else {
				d.command = nil
			}
			return
		}
		b.pending, b.running = args, true
	case b.confirm != "":
		b.hint = ""
		b.answer.edit(k)
	case k == '\t':
		b.complete()
	case k == keyUp || k == keyDown:
		if b.index == len(d.historyLines) {
			b.draft = string(b.text)
		}
		if k == keyUp {
			b.index = max(0, b.index-1)
		} else {
			b.index = min(len(d.historyLines), b.index+1)
		}
		b.hint = ""
		if b.index < len(d.historyLines) {
			b.setText(d.historyLines[b.index])
		} else {
			b.setText(b.draft)
		}
	default:
		if b.edit(k) {
			b.hint = ""
		}
	}
}

func (d *dashboard) commandKey(width, used int) string {
	key := "  : command"
	if d.command != nil && d.command.hidden {
		if d.command.running {
			key = "  : running"
		} else {
			key = "  : result"
		}
	}
	if used+len(key) <= width {
		return key
	}
	if used+7 <= width {
		return "  : cmd"
	}
	return ""
}

// The command line occupies the two footer rows in every view. The result
// floats over the same live view with its own scroll position.
func (b *commandBar) heading() string {
	if b.scriptVerb != "" {
		return b.scriptVerb + " -- [script]"
	}
	return string(b.text)
}

func (d *dashboard) drawCommand(lines []string, width int) {
	b := d.command
	if b.result != nil {
		d.drawCommandResult(lines, width)
		return
	}
	row := len(lines) - 2
	prefix := "  :"
	if width < narrowWidth {
		prefix = " :"
	}
	if b.running || b.confirm != "" {
		lines[row] = d.paint(teal, cell(prefix+b.heading(), width))
	} else {
		lines[row] = d.paint(teal, prefix) + d.paint(bright, b.visible(width-len(prefix)))
	}
	hint, style := " Enter run  Esc back", dim
	if width >= 36 {
		hint = " Enter run  ↑↓ history  Esc back"
	}
	if width >= 70 {
		hint = "  Enter run   ↑↓ history   Tab complete   Esc back   Type help for commands"
	}
	switch {
	case b.running:
		hint, style = " Running…  Esc hide", teal
	case b.hint != "":
		hint, style = " "+b.hint, amber
	case b.confirm != "":
		if b.confirm == "forget" && row >= 2 {
			lines[row-2] = d.paint(amber, cell(" Jobs fail. Files stay.", width))
			lines[row-1] = d.paint(amber, cell(" Old commands may run.", width))
		}
		if b.voter != "" {
			// Even on a phone, two long IDs with the same prefix must
			// be distinguishable before granting voting rights.
			target := commandRows(" Voter: "+b.voter, width)
			lines[row-len(target)] = d.paint(amber, cell(" Full network control", width))
			for i, part := range target {
				lines[row-len(target)+1+i] = d.paint(bright, part)
			}
		}
		prompt := " Type " + b.confirm + " > "
		lines[row+1] = d.paint(amber, prompt+b.answer.visible(width-len(prompt)))
		return
	}
	lines[row+1] = d.paint(style, cell(hint, width))
}

func commandPanelWidth(width int) int { return min(132, max(23, width*9/10)) }

func (d *dashboard) drawCommandResult(lines []string, width int) {
	b := d.command
	w := commandPanelWidth(width)
	inner := w - 4
	if b.rows == nil || b.wrapWidth != inner {
		b.rows, b.wrapWidth = commandRows(b.result.output, inner), inner
	}
	b.page = min(len(b.rows), len(lines)-8)
	b.top = min(b.top, len(b.rows)-b.page)
	title, style := "Command", teal
	if b.result.publish != nil {
		title, style = "Publish?", amber
	} else if b.result.failed {
		title, style = "Error", coral
	} else if b.result.truncated {
		title, style = "Truncated", amber
	}
	note := ""
	if w >= 35 && len(b.rows) > b.page {
		note = fmt.Sprintf("%d–%d / %d", b.top+1, b.top+b.page, len(b.rows))
	}
	rule := d.paint(edge, strings.Repeat("─", inner))
	rows := []string{d.paint(style, cell(":"+b.heading(), inner)), rule}
	rows = append(rows, b.rows[b.top:b.top+b.page]...)
	keys := "↑↓  e edit Esc back"
	if inner >= 38 {
		keys = "↑↓ scroll  e edit  : command  Esc back"
	}
	if inner >= 56 {
		keys = "↑↓ scroll   PgUp/Dn page   e edit   : command   Esc back"
	}
	if b.result.publish != nil {
		keys = "y publish Esc cancel"
	}
	rows = append(rows, rule, d.paint(dim, cell(keys, inner)))
	d.overlayPanel(lines, d.panel(w, title, note, rows, memoryGroup{}), width, w)
}

// Keep CLI columns intact on wide screens. Prefer line breaks between
// words on mobile, splitting long IDs and paths only at grapheme boundaries.
func commandRows(output string, width int) []string {
	var rows []string
	for raw := range strings.SplitSeq(output, "\n") {
		line := safeText(raw)
		g := uniseg.NewGraphemes(line)
		start, used, split, splitWidth := 0, 0, 0, 0
		for g.Next() {
			from, to := g.Positions()
			if used+g.Width() > width {
				if split <= start || strings.TrimSpace(line[start:split]) == "" {
					split, splitWidth = from, used
				}
				rows = append(rows, cell(line[start:split], width))
				start, used = split, used-splitWidth
			}
			used += g.Width()
			if g.LineBreak() == uniseg.LineCanBreak {
				split, splitWidth = to, used
			}
		}
		rows = append(rows, cell(line[start:], width))
	}
	return rows
}

// Complete command words and job flags. Never expand a path or
// reinterpret a quoted argument in the command buffer.
func (b *commandBar) complete() {
	if b.cursor != len(b.text) {
		return
	}
	line := string(b.text)
	cut := strings.LastIndexAny(line, " \t") + 1
	prefix := line[cut:]
	parts, err := splitWords(line[:cut])
	if len(parts) > 0 && parts[0] == "gdac" {
		parts = parts[1:]
	}
	if err != nil {
		return
	}
	for len(parts) > 0 && strings.HasPrefix(parts[0], "-") {
		n := 1
		switch parts[0] {
		case "--via", "--dir", "--request-id":
			n = 2
		}
		if len(parts) < n {
			return
		}
		parts = parts[n:]
	}
	help := len(parts) > 0 && parts[0] == "help"
	if help {
		parts = parts[1:]
	}
	// Keep local runtime operations discoverable through help only.
	b.hint = ""
	if !help && len(parts) > 0 && parts[0] == "runtime" {
		return
	}
	var names []string
	switch {
	case len(parts) > 0 && (parts[0] == "submit" || parts[0] == "check") && strings.HasPrefix(prefix, "--"):
		if slices.Contains(parts, "--") {
			return
		}
		for flag := range jobFlags {
			if flag != "--details" || parts[0] == "check" {
				names = append(names, flag)
			}
		}
		slices.Sort(names)
	case len(parts) == 0:
		names = commandNames("")
	case len(parts) == 1:
		names = commandNames(parts[0])
	case len(parts) == 2 && parts[0] == "runtime" && parts[1] == "setup":
		names = []string{"native", "venv", "docker"}
	case len(parts) == 2 && parts[0] == "runtime" && parts[1] == "check":
		names = []string{"native", "venv", "docker", "--all"}
	default:
		return
	}
	var matches []string
	for _, name := range names {
		if !help && (len(parts) == 0 && name == "runtime" ||
			len(parts) == 1 && parts[0] == "node" && name == "allow-unsandboxed") {
			continue
		}
		if strings.HasPrefix(name, prefix) {
			matches = append(matches, name)
		}
	}
	if len(matches) == 1 {
		b.setText(line[:cut] + matches[0] + " ")
	} else {
		b.hint = strings.Join(matches, "  ")
	}
}
