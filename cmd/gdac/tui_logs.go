package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/identity"
)

// One bounded chunk per explicit request. A late reply can only populate
// its original view, even when the user reopens the same command.
const logChunk = 64 << 10

type logSource struct {
	node, id, label string
}
type logView struct {
	commands  []logSource
	index     int
	offset    int64
	pending   bool
	status    string
	data      []byte
	top, page int
}
type logReply struct {
	view *logView
	data []byte
	err  error
}

func (m *actionMenu) openLogs(j *control.Job) {
	var sources []logSource
	main := 0
	for i, a := range j.Attempts {
		main = len(sources)
		for _, cmd := range a.Commands() {
			label := fmt.Sprintf("%d · %s", i+1, cmd.Kind)
			if cmd.Reason != "" {
				label += " (" + cmd.Reason + ")"
			}
			sources = append(sources, logSource{a.Node, cmd.ID, label})
		}
	}
	m.log = &logView{commands: sources, index: main, pending: true}
}

func (m *actionMenu) logInput(k rune) {
	v := m.log
	next := &logView{commands: v.commands, index: v.index, pending: true}
	switch k {
	case 27, 'q', 'h':
		m.log = nil
		return
	case keyLeft, 'K':
		if v.index == 0 {
			return
		}
		next.index--
	case keyRight, 'J':
		if v.index+1 == len(v.commands) {
			return
		}
		next.index++
	case '[':
		if v.offset == 0 {
			return
		}
		next.offset = v.offset - logChunk
	case ']':
		if len(v.data) < logChunk {
			return
		}
		next.offset = v.offset + logChunk
	case 'r':
		next.offset, next.top = v.offset, v.top
	default:
		v.top = scrollOffset(k, v.top, v.page)
		return
	}
	m.log = next
}

func (d *dashboard) currentLog() *logView {
	if d.menu != nil {
		return d.menu.log
	}
	return nil
}

func (v *logView) start(parent context.Context, client *api.Client, replies chan<- logReply) context.CancelFunc {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	go func() {
		defer cancel()
		v.request(ctx, client, replies)
	}()
	return cancel
}

func (v *logView) request(ctx context.Context, client *api.Client, replies chan<- logReply) {
	source := v.commands[v.index]
	var result api.Log
	var err error
	if !identity.ValidName(source.id) || !identity.ValidName(source.node) {
		err = fmt.Errorf("invalid log target")
	} else {
		err = client.Call(ctx, source.node, fmt.Sprintf("/v1/logs/%s?offset=%d", source.id, v.offset), nil, &result)
	}
	select {
	case replies <- logReply{v, result.Data, err}:
	case <-ctx.Done():
	}
}

func (d *dashboard) logFrame(width, height int) string {
	v := d.menu.log
	cmd := v.commands[v.index]
	head := fmt.Sprintf("Logs  %d/%d", v.index+1, len(v.commands))
	if width >= 50 {
		head += "  ·  " + cmd.node + "  ·  " + shortID(d.view.Jobs, d.menu.id)
	}
	lines := []string{d.paint(bright, cell(" "+head, width)), d.paint(teal, cell(" Attempt "+cmd.label, width)), d.paint(edge, strings.Repeat("─", width))}
	s := detailSheet{d: d, width: width}
	if v.status != "" {
		s.line(amber, v.status)
	} else if len(v.data) == 0 {
		s.line(dim, "No output yet")
	} else {
		s.wrap(strings.TrimSuffix(strings.ToValidUTF8(string(v.data), "�"), "\n"))
	}
	v.page = height - 6
	v.top = min(v.top, max(0, len(s.lines)-v.page))
	end := min(len(s.lines), v.top+v.page)
	lines = append(lines, s.lines[v.top:end]...)
	for len(lines) < height-3 {
		lines = append(lines, strings.Repeat(" ", width))
	}
	where := fmt.Sprintf(" %d–%d/%d", v.top+1, end, len(s.lines))
	if v.offset > 0 || len(v.data) == logChunk {
		where += fmt.Sprintf("  Chunk %d", v.offset/logChunk+1)
	}
	lines = append(lines, d.paint(columnHead, cell(where, width)))
	keys := " ↑↓ scroll   PgUp/Dn page   ←→ command   [ ] chunk"
	if width < 52 {
		keys = " ↑↓ move  ←→ command"
	}
	lines = append(lines, d.paint(dim, cell(keys, width)), d.paint(dim, cell(" r refresh  Esc back", width)))
	return strings.Join(lines, "\r\n")
}
