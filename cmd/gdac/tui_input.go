package main

import (
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// cursor counts runes, scrollX counts terminal columns. Only complete
// grapheme clusters can appear on either side of the insertion point.
type lineEditor struct {
	text    []rune
	cursor  int
	scrollX int
}

func (e *lineEditor) setText(s string) {
	e.text = []rune(s)
	e.cursor, e.scrollX = len(e.text), 0
}

// Snap a rune position inside a cluster to its left or right edge.
func (e *lineEditor) boundary(pos int, forward bool) int {
	if pos <= 0 || pos >= len(e.text) {
		return min(max(0, pos), len(e.text))
	}
	g := uniseg.NewGraphemes(string(e.text))
	start := 0
	for g.Next() {
		end := start + utf8.RuneCountInString(g.Str())
		if end >= pos {
			if end == pos || forward {
				return end
			}
			return start
		}
		start = end
	}
	return len(e.text)
}

// edit reports a change to the text, so moving the cursor preserves errors.
func (e *lineEditor) edit(k rune) bool {
	switch k {
	case keyLeft, 2: // Ctrl+B
		e.cursor = e.boundary(e.cursor-1, false)
		return false
	case keyRight, 6: // Ctrl+F
		e.cursor = e.boundary(e.cursor+1, true)
		return false
	case keyHome, 1: // Ctrl+A
		e.cursor = 0
		return false
	case keyEnd, 5: // Ctrl+E
		e.cursor = len(e.text)
		return false
	case 21: // Ctrl+U
		e.setText("")
	case 127, 8:
		if e.cursor == 0 {
			return false
		}
		prev := e.boundary(e.cursor-1, false)
		e.text = slices.Delete(e.text, prev, e.cursor)
		e.cursor = prev
	case keyDelete:
		if e.cursor == len(e.text) {
			return false
		}
		e.text = slices.Delete(e.text, e.cursor, e.boundary(e.cursor+1, true))
	default:
		if k < 0 || unicode.IsControl(k) || len(e.text) >= 2048 {
			return false
		}
		e.text = slices.Insert(e.text, e.cursor, k)
		e.cursor++
	}
	// An edit can join the adjacent characters into a single emoji.
	e.cursor = e.boundary(e.cursor, true)
	return true
}

func (e *lineEditor) visible(width int) string {
	if width < 3 {
		return cell("▏", width)
	}
	before := safeText(string(e.text[:e.cursor]))
	after := safeText(string(e.text[e.cursor:]))
	left, right := uniseg.StringWidth(before), uniseg.StringWidth(after)
	// Keep the window still until the cursor approaches an edge. Leave
	// room to see the next character and the truncation marker on each side.
	margin := min(3, (width-1)/2)
	overflow := max(0, left+1+right-width)
	first := max(0, left+1+margin-width)
	last := max(0, left-margin)
	e.scrollX = min(overflow, last, max(first, e.scrollX))
	if e.scrollX > 0 {
		g := uniseg.NewGraphemes(before)
		for skip := e.scrollX + 1; g.Next(); {
			skip -= g.Width()
			if skip <= 0 {
				_, end := g.Positions()
				before = "…" + before[end:]
				break
			}
		}
	}
	return cell(before+"▏"+after, width)
}
