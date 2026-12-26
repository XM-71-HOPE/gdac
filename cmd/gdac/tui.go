package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

const (
	dim       = "38;5;245"
	teal      = "1;38;5;80"
	green     = "38;5;114"
	amber     = "38;5;215"
	coral     = "38;5;210"
	highlight = "1;38;5;231;48;5;24"
)

type dashboard struct {
	home     string
	view     api.Status
	nodes    bool
	color    bool
	selected string
	filter   string
	prompt   string
	text     []rune
	target   string
	notice   string
	offline  string
	busy     bool
}

func (d dashboard) paint(code, text string) string {
	if !d.color || code == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// Bound terminal columns rather than UTF-8 bytes. User-supplied text cannot
// inject escape sequences into the dashboard.
func cell(text string, width int) string {
	if width <= 0 {
		return ""
	}
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	used := uniseg.StringWidth(s)
	if used <= width {
		return s + strings.Repeat(" ", width-used)
	}
	g := uniseg.NewGraphemes(s)
	var b strings.Builder
	used = 0
	for g.Next() {
		if used+g.Width() >= width {
			break
		}
		b.WriteString(g.Str())
		used += g.Width()
	}
	return b.String() + "…" + strings.Repeat(" ", width-used-1)
}

func (d *dashboard) ids() []string {
	if d.nodes {
		return slices.Sorted(maps.Keys(d.view.Fleet))
	}
	ids := slices.Sorted(maps.Keys(d.view.Jobs))
	ids = slices.DeleteFunc(ids, func(id string) bool {
		return !strings.Contains(strings.ToLower(id+" "+d.view.Jobs[id].Spec.Name), strings.ToLower(d.filter))
	})
	slices.SortStableFunc(ids, func(x, y string) int {
		a, b := d.view.Jobs[x], d.view.Jobs[y]
		if (a.Result == "") != (b.Result == "") {
			if a.Result == "" {
				return -1
			}
			return 1
		}
		return a.Rank.Compare(b.Rank)
	})
	return ids
}

func (d *dashboard) move(by int) {
	ids := d.ids()
	if len(ids) == 0 {
		d.selected = ""
		return
	}
	idx := max(0, slices.Index(ids, d.selected))
	d.selected = ids[min(len(ids)-1, max(0, idx+by))]
}

func (d *dashboard) frame(width, height int) string {
	width--
	if width < 50 || height < 12 {
		return "\x1b[H\x1b[JGDAC needs 51 columns and 12 rows. Press q to quit."
	}
	d.move(0)
	var lines []string
	line := func(c, s string) { lines = append(lines, d.paint(c, cell(s, width))) }
	line(teal, fmt.Sprintf("  GDAC    /    %s    ·    %d jobs    ·    %d nodes", map[bool]string{false: "Jobs", true: "Nodes"}[d.nodes], len(d.view.Jobs), len(d.view.Fleet)))
	if d.offline != "" {
		line(coral, "  Disconnected · showing last snapshot   "+d.offline)
	} else {
		leader := d.view.Leader
		if leader == "" {
			leader = "electing"
		}
		line(dim, fmt.Sprintf("  Scheduler  %s    ·    Term %d    ·    Refresh 1s", leader, d.view.Term))
	}
	line("", "")
	nameWidth := max(8, width-51)
	if d.nodes {
		line(dim, "  NODE                   GPUs    HOST RAM      STATE")
	} else {
		line(dim, "  "+cell("JOB", 12)+cell("NAME", nameWidth)+cell("PRIORITY", 11)+cell("STATE", 15)+"NODE")
	}
	ids := d.ids()
	rows := height - 10
	start := min(max(0, slices.Index(ids, d.selected)-rows/2), max(0, len(ids)-rows))
	for _, id := range ids[start:min(start+rows, len(ids))] {
		var label, style string
		if d.nodes {
			n := d.view.Fleet[id].Hardware
			state := "ready"
			if n.Unavailable != "" {
				state = n.Unavailable
				style = coral
			}
			label = cell(id, 23) + cell(fmt.Sprint(len(n.GPUs)), 8) + cell(n.RAM.String(), 14) + state
		} else {
			j := d.view.Jobs[id]
			node, state, _ := jobLine(d.view, j)
			switch state {
			case "running":
				style = green
			case "failed", "unknown":
				style = coral
			case "paused", "preempted", "interrupting":
				style = amber
			case "succeeded", "cancelled":
				style = dim
			}
			p, _ := json.Marshal(j.Priority)
			label = cell(shortID(d.view.Jobs, id), 12) + cell(j.Spec.Name, nameWidth) + cell(strings.Trim(string(p), "\""), 11) + cell(state, 15) + node
		}
		if id == d.selected {
			line(highlight, "› "+label)
		} else {
			line(style, "  "+label)
		}
	}
	if len(ids) == 0 {
		if d.filter != "" {
			line(dim, "  No matching jobs. Press / to change the filter.")
		} else {
			line(dim, "  No entries yet. Press s to submit a TOML file.")
		}
	}
	for len(lines) < height-6 {
		line("", "")
	}
	line(dim, strings.Repeat("─", width))
	if j := d.view.Jobs[d.selected]; j != nil && !d.nodes {
		node, state, why := jobLine(d.view, j)
		line(teal, fmt.Sprintf("  %s  ·  %s  ·  %s  ·  %d attempts", j.Spec.Name, state, node, len(j.Attempts)))
		if why == "" {
			why = fmt.Sprintf("%s VRAM per card    %s RAM    Intent: %s", j.Spec.Requires.GPU.VRAM, j.Spec.Requires.RAM, j.Intent)
		}
		line("", "  Progress: "+progress(d.view, j)+"    "+why)
	} else if d.nodes && d.selected != "" {
		n := d.view.Fleet[d.selected].Hardware
		line(teal, fmt.Sprintf("  %s  ·  Shared: %t  ·  Backfill: %t", n.ID, n.Concurrent, n.Backfill))
		var gpus []string
		for _, g := range n.GPUs {
			gpus = append(gpus, fmt.Sprintf("%s %s busy  %s / %s", g.Model, usage(g), d.view.Plan.Nodes[n.ID].Peak.VRAM[g.UUID], g.VRAM))
		}
		line("", "  "+strings.Join(gpus, "    "))
	} else {
		line("", "")
		line("", "")
	}
	if d.prompt != "" {
		line(amber, "  "+d.prompt+"  "+string(d.text)+"▏")
	} else {
		note := d.notice
		if d.filter != "" && !d.nodes {
			note = "Filter: " + d.filter + "    " + note
		}
		line(amber, "  "+note)
	}
	line(dim, "  ↑↓ select   Tab jobs/nodes   / filter   q quit")
	line("", "  s submit   p pause   r resume   c cancel   + priority")
	return "\x1b[H" + strings.Join(lines, "\x1b[K\r\n") + "\x1b[K\x1b[J"
}

func (d *dashboard) input(k rune) (*control.Action, bool) {
	if k == 3 {
		return nil, true
	}
	if d.prompt != "" {
		switch k {
		case 27:
			d.prompt = ""
			return nil, false
		case 127, 8:
			if len(d.text) > 0 {
				d.text = d.text[:len(d.text)-1]
			}
		case '\n', '\r':
			prompt, value := d.prompt, string(d.text)
			d.prompt = ""
			a := &control.Action{Job: d.target, RequestID: config.ID()}
			switch prompt {
			case "Filter":
				d.filter = value
				d.move(0)
				return nil, false
			case "Submit TOML or @template":
				data, err := jobFile(d.home, value)
				if err != nil {
					d.notice = err.Error()
					return nil, false
				}
				spec, err := domain.ParseSpec(data)
				if err != nil {
					d.notice = err.Error()
					return nil, false
				}
				a.Kind, a.Job, a.Spec = "submit", "", &spec
			case "Priority":
				var p domain.Priority
				if err := p.UnmarshalText([]byte(value)); err != nil {
					d.notice = err.Error()
					return nil, false
				}
				a.Kind, a.Priority = "policy", &p
			default:
				if value != "yes" {
					d.notice = "Cancelled request"
					return nil, false
				}
				a.Kind = "cancel"
			}
			return a, false
		default:
			if !unicode.IsControl(k) && len(d.text) < 2048 {
				d.text = append(d.text, k)
			}
		}
		return nil, false
	}
	switch k {
	case 'q':
		return nil, true
	case 'k':
		d.move(-1)
	case 'j':
		d.move(1)
	case '\t':
		d.nodes = !d.nodes
		d.selected = ""
		d.move(0)
	case '/', 's', 'p', 'r', 'c', '+':
		if d.busy || d.offline != "" || d.nodes {
			return nil, false
		}
		d.text = nil
		d.target = d.selected
		if k == '/' {
			d.prompt = "Filter"
			return nil, false
		}
		if k == 's' {
			d.prompt = "Submit TOML or @template"
			return nil, false
		}
		if d.selected == "" {
			return nil, false
		}
		if k == '+' {
			d.prompt = "Priority"
			return nil, false
		}
		if k == 'c' {
			d.prompt = "Cancel " + d.selected + "? Type yes"
			if d.view.Jobs[d.selected].Suspended() {
				d.prompt = "Resume on the original GPU to cancel " + d.selected + "? Type yes"
			}
			return nil, false
		}
		return &control.Action{Job: d.selected, Kind: map[rune]string{'p': "pause", 'r': "resume"}[k], RequestID: config.ID()}, false
	}
	return nil, false
}

func tui(c *api.Client, node, home string, out io.Writer) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("tui requires an interactive terminal")
	}
	prev, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer term.Restore(fd, prev)
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(out, "\x1b[?25h\x1b[?1049l")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	keys := make(chan rune, 16)
	go func() {
		defer close(keys)
		reader := bufio.NewReader(os.Stdin)
		for {
			k, _, err := reader.ReadRune()
			if err != nil {
				return
			}
			if k == 27 && reader.Buffered() >= 2 {
				data, _ := reader.Peek(2)
				switch string(data) {
				case "[A":
					k = 'k'
					reader.Discard(2)
				case "[B":
					k = 'j'
					reader.Discard(2)
				}
			}
			select {
			case keys <- k:
			case <-ctx.Done():
				return
			}
		}
	}()
	type update struct {
		st  api.Status
		err error
	}
	views := make(chan update, 1)
	notifications := make(chan string, 1)
	d := dashboard{home: home, offline: "connecting", color: os.Getenv("NO_COLOR") == ""}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	polling := false
	refresh := func() {
		if polling {
			return
		}
		polling = true
		go func() {
			var u update
			short, stop := context.WithTimeout(ctx, 3*time.Second)
			defer stop()
			u.err = c.Call(short, node, "/v1/status", nil, &u.st)
			views <- u
		}()
	}
	refresh()
	for {
		w, h, _ := term.GetSize(fd)
		fmt.Fprint(out, d.frame(w, h))
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			refresh()
		case u := <-views:
			polling = false
			if u.err != nil {
				d.offline = u.err.Error()
			} else {
				d.view = u.st
				d.offline = ""
			}
		case msg := <-notifications:
			d.busy = false
			d.notice = msg
			refresh()
		case k, ok := <-keys:
			a, quit := d.input(k)
			if quit || !ok {
				return nil
			}
			if a != nil {
				d.busy = true
				d.notice = "Sending " + a.Kind + "…"
				go func() {
					var j control.Job
					if err := c.Call(ctx, node, "/v1/actions", a, &j); err != nil {
						notifications <- err.Error()
						return
					}
					notifications <- j.ID + "  " + a.Kind + " accepted"
				}()
			}
		}
	}
}
