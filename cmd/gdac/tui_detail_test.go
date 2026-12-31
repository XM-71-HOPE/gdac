package main

import (
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/domain"
)

func TestInspectorFields(t *testing.T) {
	for _, width := range []int{24, 38, 51, 80, 120} {
		for _, color := range []bool{false, true} {
			d := dashboardFixture()
			d.color = color
			d.view.Access = cluster.Viewer
			j := d.view.Jobs["a"]
			j.Problem = strings.Repeat("等待可用显存 ", 16) + "\nlast reason"
			j.Spec.Description = "第一段🧪\n\nsecond line"
			render := func(keys string, want ...string) {
				t.Helper()
				if a := typeKeys(&d, keys); a != nil || d.selected != "a" {
					t.Fatal("navigation changed the job", a, d.selected)
				}
				frame := strings.Join(checkedRows(t, &d, width, 26), "\n")
				for _, text := range want {
					if !strings.Contains(frame, text) {
						t.Fatalf("%dx26 keys %q missing %q\n%s", width, keys, text, frame)
					}
				}
			}
			checkedRows(t, &d, width, 26)
			render("lJJ", "› Reason", "Desc", "J/K field", "Space expand")
			render(" ", "▾ Reason", "last reason", "Space fold")
			render("J", "› Desc", "Space expand")
			render(" ", "▾ Description", "第一段🧪", "second line")
			render(" ", "› Desc")
			render("K", "› Reason")
			render("vJ", "Job JSON", "J/K scroll")
			if d.scroll != 1 {
				t.Fatal("JSON no longer scrolls by line")
			}
			render("v", "› Reason")
			typeKeys(&d, " j")
			frame := strings.Join(checkedRows(t, &d, width, 26), "\n")
			if d.selected != "b" || d.detail.expanded || !strings.Contains(frame, "Not set") || strings.Contains(frame, "last reason") {
				t.Fatal("stale details after switching jobs", frame)
			}
		}
	}
}

func TestInspectorLongDescription(t *testing.T) {
	d := dashboardFixture()
	d.query.setScope("all")
	j := d.view.Jobs["a"]
	j.Result = "failed"
	// At 24 columns a full-width inspector fits 21 cells after the indent.
	first := strings.Repeat("a", 20)
	j.Spec.Description = first + "👩‍💻\n\nline 4\n" + strings.Repeat("e\u0301中\n", 12) + "last\x1b[2J"
	d.selected = j.ID
	d.details = true
	frame := func() []string { return checkedRows(t, &d, 24, 12) }
	frame()
	typeKeys(&d, "JJJ ")
	rows := frame()
	if !strings.Contains(rows[4], "1–2/17") || !strings.Contains(rows[5], "▾ Description") || strings.TrimSpace(rows[6]) != first || strings.TrimSpace(rows[7]) != "👩‍💻" {
		t.Fatal(rows)
	}
	d.input('d')
	if next := frame(); next[6] != rows[7] || strings.TrimSpace(next[7]) != "" {
		t.Fatal("lost blank line", next)
	}
	d.input('u')
	frame()
	d.input(keyPgDown)
	if next := frame(); strings.TrimSpace(next[6]) != "" || strings.TrimSpace(next[7]) != "line 4" {
		t.Fatal("skipped lines on page down", next)
	}
	d.input(keyPgUp)
	if frame()[6] != rows[6] {
		t.Fatal("page up")
	}
	d.input(keyEnd)
	if next := frame(); !strings.Contains(next[4], "16–17/17") || strings.TrimSpace(next[6]) != "e\u0301中" || !strings.Contains(next[7], "last [2J") {
		t.Fatal("end or sanitation", next)
	}
	d.input(keyHome)
	if frame()[6] != rows[6] {
		t.Fatal("home")
	}
	checkedRows(t, &d, 96, 24)
	d.input(' ')
	if !strings.Contains(strings.Join(frame(), "\n"), "› Desc") {
		t.Fatal("lost focus after resize and fold")
	}
	d.input('J')
	if !strings.Contains(frame()[7], "› Closed") {
		t.Fatal("missing date on closed job")
	}
}

func TestInspectorNodeRefresh(t *testing.T) {
	d := dashboardFixture()
	d.view.Access = cluster.Viewer
	d.view.Endpoints["box"] = "https://" + strings.Repeat("host", 32) + "\nendpoint end"
	typeKeys(&d, "2l")
	frame := func() string { return strings.Join(checkedRows(t, &d, 38, 18), "\n") }
	for i := 0; i < 30 && !strings.Contains(frame(), "› Endpoint"); i++ {
		d.input('J')
	}
	d.input(' ')
	if result := frame(); !strings.Contains(result, "▾ Endpoint") || !strings.Contains(result, "endpoint end") {
		t.Fatal(result)
	}
	// Additional rows above Endpoint must not move the cursor to Role.
	d.view.Health["box"] = api.NodeHealth{Presence: "online", Readiness: "ready", LastSeenAt: 1}
	d.view.Endpoints["box"] = "https://new-host"
	if result := frame(); !strings.Contains(result, "▾ Endpoint") || !strings.Contains(result, "https://new-host") || strings.Contains(result, "endpoint end") {
		t.Fatal(result)
	}
	typeKeys(&d, "\r")
	if d.menu == nil {
		t.Fatal("Enter did not open the node menu")
	}
	typeKeys(&d, "h ")
	for i := 0; i < 30 && !strings.Contains(frame(), "› Model"); i++ {
		d.input('J')
	}
	d.input(' ')
	frame()
	facts := d.view.Fleet["box"]
	facts.Hardware.GPUs = append([]domain.GPU{{UUID: "another", Model: "Other card"}}, facts.Hardware.GPUs...)
	d.view.Fleet["box"] = facts
	if result := frame(); !strings.Contains(result, "▾ Model") || !strings.Contains(result, "RTX 4090") {
		t.Fatal("lost GPU on refresh", result)
	}
	facts.Hardware.GPUs = facts.Hardware.GPUs[:1]
	d.view.Fleet["box"] = facts
	if result := frame(); d.detail.expanded || strings.Contains(result, "RTX 4090") {
		t.Fatal("removed GPU", result)
	}
	d.input('j')
	if result := frame(); d.scroll != 0 || !strings.Contains(result, "› entry") {
		t.Fatal("node switch", result)
	}
}
