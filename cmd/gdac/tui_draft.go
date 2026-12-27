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
		return editableJob(d.view, ref)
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
		d.draft.top = 0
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
		if b.invalid == nil && b.descriptionID == "" {
			b.prompt, b.problem = "save", ""
			b.setText("")
		}
	case 's':
		if b.invalid != nil || b.target != "" {
			return nil
		}
		b.top = 0
		if reason := d.writeRestriction(); reason != "" {
			b.problem = reason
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
		if b.descriptionID != "" {
			b.problem = "Saving description…"
		}
		return b.action(b.request)
	default:
		b.top = scrollOffset(k, b.top, b.page)
	}
	return nil
}

func (d *dashboard) drawDraft(lines []string, width int) {
	b := d.draft
	w := min(88, max(23, width*9/10))
	inner := w - 4
	title, note := b.title(), ""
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
		if b.descriptionID != "" {
			name := b.spec.Name
			if j := d.view.Jobs[b.descriptionID]; j != nil {
				name = j.Spec.Name
			}
			add(teal, shortID(d.view.Jobs, b.descriptionID)+"  ·  "+name)
		}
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
		if b.rows == nil || b.wrapWidth != inner {
			b.rows, b.wrapWidth = commandRows(b.preview, inner), inner
		}
		// A long server error may span a whole phone screen. Scroll it
		// with the draft so the reason and the editor shortcut stay accessible.
		var messages []string
		bodyAt := 0
		if problem != "" {
			messages = commandRows(problem, inner)
			bodyAt = len(messages) + 1 // separator
		}
		total := bodyAt + len(b.rows)
		b.page = min(total, len(lines)-7-len(rows))
		b.top = min(b.top, total-b.page)
		if w >= 35 && b.page < total {
			note = fmt.Sprintf("%d–%d / %d", b.top+1, b.top+b.page, total)
		}
		for i := b.top; i < b.top+b.page; i++ {
			if i < len(messages) {
				add(amber, messages[i])
				continue
			}
			if i < bodyAt {
				rows = append(rows, rule)
				continue
			}
			line := b.rows[i-bodyAt]
			style := ""
			if b.descriptionID == "" && strings.HasPrefix(line, "[") {
				style = teal
			}
			if b.descriptionID == "" && strings.HasPrefix(line, "#") {
				style = dim
			}
			add(style, line)
		}
		rows = append(rows, rule)
		keys := "e edit"
		if d.writeRestriction() != "" && b.invalid == nil {
			keys += "  read-only"
			if b.descriptionID == "" && inner >= 29 {
				keys += "  t template"
			}
		} else if b.invalid == nil && b.descriptionID != "" {
			keys += "  s save"
		} else if b.invalid == nil {
			if b.target == "" {
				keys += "  s submit"
			}
			if inner >= 29 {
				keys += "  t template"
			}
		}
		add(bright, keys)
		keys = "↑↓ scroll  Esc back"
		if b.descriptionID == "" && b.invalid == nil && inner < 29 {
			keys = "t save as  Esc back"
		}
		if inner >= 45 {
			keys = "↑↓ scroll  PgUp/Dn page  Esc discard"
		}
		add(dim, keys)
	}
	d.overlayPanel(lines, d.panel(w, title, note, rows, memoryGroup{}), width, w)
}
