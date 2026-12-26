package main

import (
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
	"github.com/rivo/uniseg"
)

func TestDashboard(t *testing.T) {
	d := dashboard{view: api.Status{Leader: "node", Jobs: map[string]*control.Job{
		"h": {ID: "h", Spec: domain.Spec{Name: "训练\x1b[2J"}, Rank: domain.Rank{Priority: 10}},
		"l": {ID: "l", Spec: domain.Spec{Name: "second"}},
	}}}
	frame := d.frame(80, 24)
	if strings.Contains(frame, "\x1b[2J") || !strings.Contains(frame, "Jobs") || d.selected != "h" {
		t.Fatal(frame)
	}
	if len(strings.Split(frame, "\r\n")) != 24 {
		t.Fatal("invalid frame height")
	}
	for _, width := range []int{1, 3, 7, 20} {
		if uniseg.StringWidth(cell("📙章节 detail", width)) != width {
			t.Fatal(width)
		}
	}
	d.input('j')
	if a, _ := d.input('p'); a == nil || a.Job != "l" || a.Kind != "pause" {
		t.Fatal(a)
	}
	if a, _ := d.input('c'); a != nil {
		t.Fatal("cancel needs confirmation")
	}
	d.input('y')
	d.input('e')
	d.input('s')
	if a, _ := d.input('\r'); a == nil || a.Job != "l" || a.Kind != "cancel" {
		t.Fatal(a)
	}
	d.input('\t')
	if !strings.Contains(d.frame(78, 18), "Nodes") {
		t.Fatal("missing nodes tab")
	}
}
