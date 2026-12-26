package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"gdac/internal/config"
	"gdac/internal/control"
	"golang.org/x/term"
)

type draftView struct {
	*jobDraft
	lineEditor
	prompt, problem string
	top, page       int
	request         string
	sending         bool
	wrapWidth       int
	rows            []string
}

func (d *dashboard) openEditor(args ...string) error {
	b, err := openDraft(d.home, args, func(ref string) (*control.Job, error) {
		return control.ResolveJob(d.view.Jobs, ref)
	})
	if err != nil {
		return err
	}
	d.draft = &draftView{jobDraft: b}
	return nil
}

// Called only between key reads. Restore cooked input and leave the alternate
// screen for the child, then force a full repaint even if it failed.
func (d *dashboard) runEditor(ctx context.Context, fd int, prev *term.State, out io.Writer) error {
	b := d.draft
	if err := term.Restore(fd, prev); err != nil {
		return err
	}
	fmt.Fprint(out, "\x1b[?25h\x1b[?1049l")
	oldPreview := b.preview
	err := b.editFile(ctx)
	if _, rawErr := term.MakeRaw(fd); rawErr != nil {
		return rawErr
	}
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l")
	b.top = 0
	b.rows = nil
	if err != nil {
		b.problem = err.Error()
		return nil
	}
	b.problem = ""
	if oldPreview != b.preview {
		b.request = ""
	}
	if b.target != "" && b.invalid == nil {
		d.saveDraft(b.target, b.original)
	}
	return nil
}

func (d *dashboard) saveDraft(name string, original []byte) {
	if err := changeTemplate(d.home, name, d.draft.data, original); err != nil {
		d.draft.problem = err.Error()
		return
	}
	name, _ = templateName(name)
	d.notice = "Saved " + name
	d.draft = nil
	if d.tab == templatesTab {
		d.selected = name
		d.reloadTemplates()
	}
}

func (d *dashboard) draftInput(k rune) *control.Action {
	b := d.draft
	if b.sending {
		return nil
	}
	if b.prompt != "" {
		switch k {
		case 27:
			if b.prompt == "new" || b.prompt == "remove" {
				d.draft = nil
			} else {
				b.prompt, b.problem = "", ""
			}
		case '\r', '\n':
			value := string(b.text)
			switch b.prompt {
			case "new":
				if err := d.openEditor("template", "new", value); err != nil {
					b.problem = err.Error()
				}
			case "remove":
				if value != "yes" {
					b.problem = "Type yes to remove " + b.target
					b.setText("")
				} else if err := changeTemplate(d.home, b.target, nil, b.original); err != nil {
					b.problem = err.Error()
				} else {
					d.notice = "Removed " + b.target
					d.draft = nil
					d.reloadTemplates()
				}
			case "save":
				d.saveDraft(value, nil)
			}
		default:
			if b.edit(k) {
				b.problem = ""
			}
		}
		return nil
	}
	switch k {
	case 27, 'q':
		d.draft = nil
	case 'e':
		b.wantEdit = true
	case 't':
		if b.invalid == nil {
			b.prompt, b.problem = "save", ""
			b.setText("")
		}
	case 's':
		if b.invalid != nil || b.target != "" {
			return nil
		}
		if d.busy || d.offline != "" {
			b.problem = "Waiting for the dashboard to reconnect or finish a request"
			return nil
		}
		if b.request == "" {
			b.request = config.ID()
		}
		b.sending = true
		b.problem = "Submitting…"
		return &control.Action{Kind: "submit", Spec: &b.spec, RequestID: b.request}
	default:
		b.top = scrollOffset(k, b.top, b.page)
	}
	return nil
}

func (d *dashboard) drawDraft(lines []string, width int) {
	b := d.draft
	w := min(88, max(23, width*9/10))
	inner := w - 4
	title, note := "Job preview", ""
	var rows []string
	add := func(style, s string) { rows = append(rows, d.paint(style, cell(s, inner))) }
	rule := d.paint(edge, strings.Repeat("─", inner))
	if b.prompt != "" {
		title = "Save template"
		label := "Name > "
		if b.prompt == "new" {
			title = "New template"
		}
		if b.prompt == "remove" {
			title = "Remove template"
			add(coral, b.target)
			label = "Type yes > "
		}
		add(teal, label+b.visible(inner-len(label)))
		rows = append(rows, rule)
		add(amber, b.problem)
		add(dim, "Enter ok  Esc back")
	} else {
		if b.target != "" {
			title = "Template " + b.target
		}
		if b.invalid != nil {
			title = "Invalid draft"
		}
		problem := b.problem
		if problem == "" && b.invalid != nil {
			problem = b.invalid.Error()
		}
		if problem != "" {
			msg := commandRows(problem, inner)
			for _, line := range msg[:min(3, len(msg))] {
				add(amber, line)
			}
			rows = append(rows, rule)
		}
		if b.rows == nil || b.wrapWidth != inner {
			b.rows, b.wrapWidth = commandRows(b.preview, inner), inner
		}
		body := b.rows
		b.page = min(len(body), len(lines)-len(rows)-7)
		b.top = min(b.top, len(body)-b.page)
		if w >= 35 && b.page < len(body) {
			note = fmt.Sprintf("%d–%d / %d", b.top+1, b.top+b.page, len(body))
		}
		for _, line := range body[b.top : b.top+b.page] {
			style := ""
			if strings.HasPrefix(line, "[") {
				style = teal
			}
			if strings.HasPrefix(line, "#") {
				style = dim
			}
			add(style, line)
		}
		rows = append(rows, rule)
		keys := "e edit"
		if b.invalid == nil {
			if b.target == "" {
				keys += "  s submit"
			}
			if inner >= 29 {
				keys += "  t template"
			}
		}
		add(bright, keys)
		keys = "↑↓ scroll  Esc back"
		if b.invalid == nil && inner < 29 {
			keys = "t save as  Esc back"
		}
		if inner >= 45 {
			keys = "↑↓ scroll  PgUp/Dn page  Esc discard"
		}
		add(dim, keys)
	}
	d.overlayPanel(lines, d.panel(w, title, note, rows, memoryGroup{}), width, w)
}
