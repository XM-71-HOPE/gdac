package main

import (
	"fmt"
	"slices"
	"strings"

	"gdac/internal/domain"
)

func (d *dashboard) reloadTemplates() {
	names, err := templateNames(d.home)
	if err != nil {
		d.notice = err.Error()
	}
	d.templates = names
	d.templateInfo = make(map[string]templateSummary)
	d.move(0)
}

func (d *dashboard) templateInput(k rune) {
	switch k {
	case keyUp, 'k':
		d.move(-1)
	case keyDown, 'j':
		d.move(1)
	case keyPgUp:
		d.move(-d.page)
	case keyPgDown:
		d.move(d.page)
	case keyHome:
		d.move(-len(d.templates))
	case keyEnd:
		d.move(len(d.templates))
	case 'r':
		d.reloadTemplates()
	case 'n':
		d.draft = &draftView{jobDraft: &jobDraft{}, prompt: "new"}
	case 'e', 'l', keyRight, 's', '\r', '\n', 'd', 'y':
		if d.selected == "" {
			return
		}
		if k == 'e' {
			if err := d.openEditor("template", "edit", d.selected); err != nil {
				d.notice = err.Error()
			}
			return
		}
		data, err := jobFile(d.home, d.selected)
		if err != nil {
			d.notice = err.Error()
			return
		}
		b := &draftView{jobDraft: &jobDraft{}}
		b.load(data)
		switch k {
		case 'd':
			b.prompt, b.target, b.original = "remove", d.selected, data
		case 'y':
			b.prompt = "save"
		}
		d.draft = b
	}
}

// Parse visible entries once per refresh. Opening a draft always rereads
// the actual file so a stale summary cannot become a submission.
type templateSummary struct {
	job, count, vram, ram, priority, environment, description string
}

func (d *dashboard) describeTemplate(name string) templateSummary {
	if fields, ok := d.templateInfo[name]; ok {
		return fields
	}
	fields, err := readTemplateSummary(d.home, name)
	if err != nil {
		fields = templateSummary{job: "Invalid template", count: "!"}
	}
	d.templateInfo[name] = fields
	return fields
}

func readTemplateSummary(home, name string) (templateSummary, error) {
	data, err := jobFile(home, name)
	if err != nil {
		return templateSummary{}, err
	}
	spec, err := domain.ParseSpec(data)
	if err != nil {
		// A hand-written template may leave the name to submit --name.
		if spec.Name == "" {
			fallback := strings.TrimPrefix(name, "@")
			if named, overrideErr := domain.ParseNamedSpec(data, &fallback); overrideErr == nil {
				fields := describeSpec(named)
				fields.job = "(set --name)"
				return fields, nil
			}
		}
		return templateSummary{}, err
	}
	return describeSpec(spec), nil
}

func describeSpec(spec domain.Spec) templateSummary {
	g := spec.Requires.GPU
	count := fmt.Sprint(max(1, int(g.Count), len(g.Cards)))
	if g.IsZero() {
		count = "0"
	} else if g.Count == domain.All {
		count = "all"
	} else if g.Count == 0 && len(g.Cards) == 0 && g.SameAs != "" && g.SameAs != "self" && g.SameAs != spec.Name {
		count = "ref"
	}
	env := spec.Environment.Package
	if env == "" {
		env = spec.Environment.Runtime
	}
	if env == "" {
		env = "native"
	}
	return templateSummary{spec.Name, count, g.VRAM.String(), spec.Requires.RAM.String(), priority(spec.Priority), env, spec.Description}
}

func (d *dashboard) templateRow(name string, width int) string {
	marker, style := "  ", columnHead
	fields := templateSummary{"JOB NAME", "GPUs", "VRAM/GPU", "HOST RAM", "PRI", "ENVIRONMENT", ""}
	if name == "" {
		name = "LOCAL TEMPLATES"
	} else {
		style = ""
		fields = d.describeTemplate(name)
		if fields.count == "!" {
			style = amber
		}
		if d.selected == name {
			marker, style = "› ", highlight
		}
	}
	row := marker + name
	if width >= 35 {
		fieldsWidth := 15
		if width >= 47 {
			fieldsWidth += 12
		}
		if width >= 57 {
			fieldsWidth += 10
		}
		if width >= 74 {
			fieldsWidth += min(24, width-57)
		}
		row = cell(row, min(30, width-fieldsWidth))
		if width >= 74 {
			row += cell(fields.job, min(24, width-57))
		}
		row += rightCell(fields.count, 5) + rightCell(fields.vram, 10)
		if width >= 47 {
			row += rightCell(fields.ram, 12)
		}
		if width >= 57 {
			row += rightCell(fields.priority, 10)
		}
		if width >= 105 {
			row += "   " + fields.environment
		}
	}
	return d.paint(style, cell(row, width))
}

func (d *dashboard) templateRows(width, height int) []string {
	d.page = height - 8
	d.selectRow(d.templates, 0)
	lines := d.heading(width, slices.Index(d.templates, d.selected)+1, len(d.templates))
	add := func(style, text string) { lines = append(lines, d.paint(style, cell(text, width))) }
	rule := strings.Repeat("─", width)
	add(edge, rule)
	lines = append(lines, d.templateRow("", width))
	for i := d.top; i < d.top+d.page; i++ {
		switch {
		case len(d.templates) == 0 && i < 2:
			add(dim, d.emptyListRow(i, width))
		case i >= len(d.templates):
			add("", "")
		default:
			lines = append(lines, d.templateRow(d.templates[i], width))
		}
	}
	add(edge, rule)
	if d.notice == "" && d.selected != "" {
		add(dim, "  "+d.describeTemplate(d.selected).description)
	} else {
		add(amber, "  "+d.notice)
	}
	if d.selected == "" {
		d.emptyListKeys(width, add)
	} else if width >= 60 {
		add(dim, "  ↑↓ select  Tab view  r refresh  q quit"+d.commandKey(width, 40))
		add("", "  [Enter] Preview  n new  e edit  y copy  d remove")
	} else {
		add(dim, "jk move [Enter] Preview")
		add("", " n new  e edit  q quit")
	}
	return lines
}
