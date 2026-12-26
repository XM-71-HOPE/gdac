package main

import (
	"bufio"
	"strings"
	"testing"

	"gdac/internal/control"
	"github.com/rivo/uniseg"
)

func TestFilterEditing(t *testing.T) {
	d := dashboardFixture()
	d.frame(120, 24)
	typeKeys(&d, "/CA")
	d.input(keyLeft)
	for _, width := range []int{24, 38, 51, 120} {
		rows := checkedRows(t, &d, width, 24)
		if !strings.HasPrefix(strings.TrimLeft(rows[21], " "), "Filter > C▏A") ||
			!strings.Contains(rows[22], "←→ move") || !strings.Contains(rows[23], "Enter apply") {
			t.Fatal(rows[21:])
		}
	}
	typeKeys(&d, "Q\r")
	if d.filter != "CQA" || d.selected != "a" || len(d.ids()) != 1 || d.details {
		t.Fatal("editing changed the selection or applied the wrong filter")
	}
	typeKeys(&d, "/x")
	if string(d.text) != "CQAx" || d.filter != "CQA" {
		t.Fatal("editing should start with the current filter and leave it applied")
	}
	d.input(27)
	if d.filter != "CQA" {
		t.Fatal("escape changed the filter")
	}
	typeKeys(&d, "/\x15\r")
	if d.filter != "" || len(d.ids()) != 2 {
		t.Fatal("could not clear the filter")
	}
}

func TestEditorClustersAndScrolling(t *testing.T) {
	var e lineEditor
	e.setText("a训练e\u0301👩‍💻z")
	e.edit(keyLeft)
	e.edit(127)
	e.edit(keyLeft)
	e.edit(keyDelete)
	e.edit(keyLeft)
	e.edit('中')
	if got := strings.TrimSpace(e.visible(24)); got != "a训中▏练z" {
		t.Fatal(got)
	}
	e.setText("👩💻")
	e.edit(keyLeft)
	e.edit('\u200d')
	e.edit(8)
	if len(e.text) != 0 {
		t.Fatal("split joined emoji")
	}
	e.setText(strings.Repeat("训练e\u0301👩‍💻", 12))
	for _, width := range []int{4, 12, 27, 110} {
		for _, direction := range []rune{keyLeft, keyRight} {
			for range 49 {
				s := e.visible(width)
				if !strings.Contains(s, "▏") || uniseg.StringWidth(s) != width ||
					strings.ContainsAny(strings.ReplaceAll(s, "👩‍💻", ""), "👩💻") {
					t.Fatalf("broken viewport at %d: %q", width, s)
				}
				e.edit(direction)
			}
		}
	}
	e.edit(keyHome)
	if got := e.visible(10); !strings.HasPrefix(got, "▏训练") || !strings.Contains(got, "…") {
		t.Fatal(got)
	}
	e.edit(keyEnd)
	if got := e.visible(10); !strings.HasPrefix(got, "…") || !strings.HasSuffix(strings.TrimSpace(got), "👩‍💻▏") {
		t.Fatal(got)
	}
}

func TestEditingAcrossPrompts(t *testing.T) {
	d := dashboardFixture()
	d.frame(96, 24)
	// Exercise actual Home, Right, Delete, End and Left sequences.
	keys := bufio.NewReader(strings.NewReader("+137\x1b[H\x1b[C\x1b[3~\x1b[F\x1b[D2\r"))
	var action *control.Action
	for {
		k, err := terminalKey(keys, -1)
		if err != nil {
			t.Fatal(err)
		}
		action, _ = d.input(k)
		if k == '\r' {
			break
		}
	}
	if action == nil || action.Priority == nil || *action.Priority != 127 || action.Job != "a" {
		t.Fatal(action)
	}
	typeKeys(&d, "\r+13")
	d.input(keyLeft)
	if a := typeKeys(&d, "2\r"); a == nil || a.Priority == nil || *a.Priority != 123 {
		t.Fatal(a)
	}
	f := d.view.Fleet["box"]
	f.Session, f.Policy = "session", &control.NodePolicy{}
	f.Hardware.Labels = []string{"lab", "dev"}
	d.view.Fleet["box"] = f
	typeKeys(&d, "h2\r")
	d.input(keyEnd)
	if a := typeKeys(&d, "\r\x01new-\x05s\r"); a == nil || a.Node == nil || a.Node.Labels == nil ||
		strings.Join(*a.Node.Labels, ",") != "new-lab,devs" {
		t.Fatal(a)
	}
}
