package main

import (
	"slices"
	"strings"

	"github.com/rivo/uniseg"
)

// A refresh can add rows above the cursor, e.g. a new attempt or a
// different GPU order. Identify repeated fields by their owner, not row.
type detailKey struct {
	group, owner, label string
}

type detailField struct {
	key            detailKey
	row            int
	value, preview string
}

func (s *detailSheet) track(label, value, preview string) {
	s.fields = append(s.fields, detailField{
		key: detailKey{s.group, s.owner, label},
		row: len(s.lines), value: value, preview: strings.TrimPrefix(preview, "  "),
	})
}

type detailCursor struct {
	key         detailKey
	index, move int
	seek        rune
	expanded    bool
	offset      int // first visible line of the expanded value
}

func (d *dashboard) resetDetail() {
	d.scroll = 0
	d.detail = detailCursor{}
}

func (d *dashboard) detailInput(k rune) {
	c := &d.detail
	if !d.raw {
		switch k {
		case 'J', 'K':
			c.expanded, c.offset = false, 0
			if k == 'J' {
				c.move++
			} else {
				c.move--
			}
			return
		case ' ':
			c.expanded, c.offset = !c.expanded, 0
			return
		}
	}
	// Keep d/u line-oriented here, including in the raw JSON viewer.
	switch k {
	case 'd', 'J':
		k = 'j'
	case 'u', 'K':
		k = 'k'
	}
	if !d.raw && c.expanded {
		c.offset = scrollOffset(k, c.offset, max(1, d.page-1))
		return
	}
	d.scroll = scrollOffset(k, d.scroll, d.page)
	if !d.raw {
		c.seek = k
	}
}

// Resolve the selection against this frame's data. Never keep a rendered
// value in the cursor. The collapsed viewport survives a temporary expansion.
func (s *detailSheet) focus(rows int) (top, position, total int) {
	d := s.d
	c := &d.detail
	i := slices.IndexFunc(s.fields, func(f detailField) bool { return f.key == c.key })
	if i < 0 {
		if c.key != (detailKey{}) {
			// The selected field disappeared. Don't open its replacement.
			c.expanded, c.offset = false, 0
		}
		i = min(c.index, len(s.fields)-1)
	}
	switch c.seek {
	case keyHome:
		i = 0
	case keyEnd:
		i = len(s.fields) - 1
	case 'j', 'k', keyPgUp, keyPgDown:
		// A manual scroll moves the cursor only when it leaves the window.
		for i+1 < len(s.fields) && s.fields[i].row < d.scroll {
			i++
		}
		for i > 0 && s.fields[i].row >= d.scroll+rows {
			i--
		}
	}
	i = min(len(s.fields)-1, max(0, i+c.move))
	f := s.fields[i]
	c.index, c.key, c.move, c.seek = i, f.key, 0, 0
	d.scroll = min(f.row, max(d.scroll, f.row-rows+1))
	if !c.expanded {
		s.lines[f.row] = d.paint(highlight, "› "+f.preview)
		return d.scroll, i + 1, len(s.fields)
	}

	// Pin the title above the wrapped value, even when it exceeds a page.
	label, value := f.key.label, f.value
	if value == "" {
		value = "No value provided"
	}
	if uniseg.StringWidth(safeText(label)) > s.width-2 {
		label, value = "Field", label+"\n"+value
	}
	s.lines[f.row] = d.paint(highlight, cell("▾ "+label, s.width))
	body := detailSheet{d: d, width: s.width}
	body.wrap(value)
	n := min(rows-1, len(body.lines))
	c.offset = min(c.offset, len(body.lines)-n)
	s.lines = slices.Insert(s.lines, f.row+1, body.lines[c.offset:c.offset+n]...)
	return max(d.scroll, f.row+1+n-rows), c.offset + 1, len(body.lines)
}

func (d *dashboard) detailKeys(width int, menu string) (string, string) {
	nav := "j/k list  h back q quit"
	keys := "J/K field  Space expand"
	if !d.raw && d.detail.expanded {
		nav = "u/d line  h back q quit"
		keys = "J/K field  Space fold"
	}
	if d.raw {
		keys = "J/K scroll  v summary"
	}
	if width >= narrowWidth {
		nav = "  j/k list  Tab view  h close  q quit"
		if !d.raw {
			nav += "  v JSON"
		}
		keys = "  " + cell(keys, 25) + "u/d line  PgUp/Dn page"
		if len(keys)+2+len(menu) <= width {
			keys += "  " + menu
		}
		nav += d.commandKey(width, len(nav))
	} else {
		if !d.raw && len(nav)+len("  v JSON") <= width {
			nav += "  v JSON"
		}
		if len(keys)+len("  PgUp/Dn") <= width {
			keys += "  PgUp/Dn"
		}
	}
	return nav, keys
}
