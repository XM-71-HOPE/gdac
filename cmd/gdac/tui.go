package main

import (
	"bufio"
	"context"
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
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"github.com/rivo/uniseg"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const (
	dim        = "38;5;146"
	edge       = "38;5;60"
	bright     = "1;38;5;231"
	activeTab  = "1;38;5;16;48;5;80"
	columnHead = "1;38;5;152"
	blue       = "38;5;111"
	teal       = "1;38;5;80"
	green      = "38;5;114"
	amber      = "38;5;215"
	coral      = "38;5;210"
	highlight  = "1;38;5;231;48;5;24"
)

type dashboardTab int

const (
	jobsTab dashboardTab = iota
	nodesTab
	overviewTab
	templatesTab
	tabCount
)

type listCursor struct {
	selected string
	top      int
}

type dashboard struct {
	home          string
	view          api.Status
	tab, previous dashboardTab
	listCursor
	cursors      [tabCount]listCursor
	templates    []string
	templateInfo map[string]templateSummary
	draft        *draftView
	overviewTop  int
	panels       overviewPanels
	menu         *actionMenu
	command      *commandBar
	historyLines []string
	history      map[cardKey]samples
	dispatch     dispatchWindow
	color        bool
	details      bool
	raw          bool
	scroll       int
	page         int
	members      map[string]cluster.Participant
	filter       string
	query        jobQuery
	filters      *filterMenu
	prompt       string
	lineEditor
	target  string
	notice  string
	offline string
	busy    bool
}

func (d *dashboard) paint(code, text string) string {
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
	s := safeText(text)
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

func safeText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, text)
}

func (d *dashboard) nodeIDs() []string {
	nodes := map[string]bool{}
	for id := range d.view.Fleet {
		nodes[id] = true
	}
	for id := range d.view.Endpoints {
		nodes[id] = true
	}
	return slices.Sorted(maps.Keys(nodes))
}

func (d *dashboard) ids() []string {
	if d.tab == templatesTab {
		return d.templates
	}
	if d.tab == nodesTab {
		return d.nodeIDs()
	}
	return d.query.ids(d.view, d.filter, time.Now().UnixMilli())
}

func (d *dashboard) move(by int) {
	d.selectRow(d.ids(), by)
}

// Keep one cursor and viewport per tab. Scroll only at a viewport edge.
func (d *dashboard) selectRow(ids []string, by int) {
	if len(ids) == 0 {
		d.selected = ""
		d.top = 0
		d.scroll = 0
		return
	}
	index := min(len(ids)-1, max(0, max(0, slices.Index(ids, d.selected))+by))
	if d.selected != ids[index] {
		d.scroll = 0
		d.selected = ids[index]
	}
	rows := max(1, d.page)
	d.top = min(max(0, len(ids)-rows), min(index, max(d.top, index-rows+1)))
}

const (
	keyUp rune = -1 - iota
	keyDown
	keyLeft
	keyRight
	keyPgUp
	keyPgDown
	keyHome
	keyEnd
	keyDelete
	keyBackTab
)

func (d *dashboard) switchTab(tab dashboardTab) {
	if d.tab == tab {
		return
	}
	if d.tab != overviewTab {
		d.cursors[d.tab] = d.listCursor
		d.previous = d.tab
	}
	d.tab = tab
	d.scroll = 0
	if tab != overviewTab {
		d.listCursor = d.cursors[tab]
		if tab == templatesTab {
			d.reloadTemplates()
		} else {
			d.move(0)
		}
	}
}

const readOnlyNotice = "Viewer: read-only"
const accessDenied = "Access denied"

func (d *dashboard) writeRestriction() string {
	switch d.view.Access {
	case cluster.Viewer:
		return readOnlyNotice
	case cluster.None:
		return accessDenied
	}
	return ""
}

func (d *dashboard) failedRefresh(err error) {
	d.dispatch = nil
	d.offline = err.Error()
	if errors.Is(err, api.ErrForbidden) {
		// A definitive denial isn't a transient disconnect. Drop the
		// privileged snapshot and stop offering controls for stale jobs.
		if d.view.Access != cluster.None && d.command != nil {
			// Discard prior output, including results still on the way. Keep
			// the running command slot until its one response is consumed.
			if d.command.running {
				d.command.discard = true
				d.command.hidden = true
			} else if d.command.result != nil {
				d.command = nil
			}
		}
		d.offline = accessDenied
		d.view = api.Status{Access: cluster.None}
		d.members, d.history, d.menu = nil, nil, nil
		d.prompt, d.notice, d.target = "", "", ""
		d.details, d.raw = false, false
	}
}

func (d *dashboard) input(k rune) (*control.Action, bool) {
	if k == 3 {
		return nil, true
	}
	if d.draft != nil {
		return d.draftInput(k), false
	}
	if d.command != nil && !d.command.hidden {
		d.commandInput(k)
		return nil, false
	}
	if d.filters != nil {
		d.filterInput(k)
		return nil, false
	}
	if k == ':' && d.prompt == "" && (d.menu == nil || !d.menu.editing) {
		if d.command != nil {
			d.command.hidden = false
		} else {
			d.openCommand()
		}
		return nil, false
	}
	if d.menu != nil {
		return d.menuInput(k), false
	}
	if d.prompt != "" {
		switch k {
		case 27:
			d.prompt = ""
			return nil, false
		case '\n', '\r':
			prompt, value := d.prompt, string(d.text)
			d.prompt = ""
			if reason := d.writeRestriction(); prompt != "Filter" && reason != "" {
				d.notice = reason
				return nil, false
			}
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
			d.edit(k)
		}
		return nil, false
	}
	switch k {
	case 'q':
		return nil, true
	case '\t', 'L':
		d.switchTab((d.tab + 1) % tabCount)
		return nil, false
	case keyBackTab, 'H':
		d.switchTab((d.tab + tabCount - 1) % tabCount)
		return nil, false
	case '1', '2', '3', '4':
		d.switchTab(dashboardTab(k - '1'))
		return nil, false
	case 'o':
		if d.tab == overviewTab {
			d.switchTab(d.previous)
		} else {
			d.switchTab(overviewTab)
		}
		return nil, false
	}
	if d.tab == templatesTab {
		d.templateInput(k)
		return nil, false
	}
	if d.tab == jobsTab {
		switch k {
		case 'f':
			d.openFilter()
			return nil, false
		case 'a':
			if d.query.scope == "all" {
				d.query.setScope("")
			} else {
				d.query.setScope("all")
			}
			d.move(0)
			return nil, false
		}
	}
	if d.tab == jobsTab && k == 'n' {
		if reason := d.writeRestriction(); reason != "" {
			d.notice = reason
			return nil, false
		}
		if err := d.openEditor("new"); err != nil {
			d.notice = err.Error()
		}
		return nil, false
	}
	if d.tab == overviewTab {
		if d.panels.tiled && d.panels.input(k) {
			return nil, false
		}
		if k == 27 || k == 'h' || k == keyLeft {
			d.switchTab(d.previous)
		} else if !d.panels.tiled {
			d.overviewTop = scrollOffset(k, d.overviewTop, d.page)
		}
		return nil, false
	}
	switch k {
	case '\r', '\n':
		if d.selected != "" {
			d.openActions()
		}
	case keyUp, 'k':
		d.move(-1)
	case keyDown, 'j':
		d.move(1)
	case 'l', keyRight:
		if k == keyRight && d.details {
			break
		}
		d.details = !d.details
		d.scroll = 0
		d.raw = false
	case 'h', 27, keyLeft:
		d.details = false
		d.raw = false
		d.scroll = 0
	case 'v':
		if d.details {
			d.raw = !d.raw
			d.scroll = 0
		}
	case 'd', 'u', 'J', 'K', keyPgUp, keyPgDown, keyHome, keyEnd:
		if d.details {
			switch k {
			case 'd', 'J':
				d.scroll++
			case 'u', 'K':
				d.scroll--
			case keyPgUp:
				d.scroll -= d.page
			case keyPgDown:
				d.scroll += d.page
			case keyHome:
				d.scroll = 0
			case keyEnd:
				d.scroll = 1 << 30
			}
			d.scroll = max(0, d.scroll)
		}
	case '/', 's', 'p', 'r', 'c', '+':
		if d.tab != jobsTab || (k != '/' && (d.busy || d.offline != "")) {
			return nil, false
		}
		d.lineEditor = lineEditor{}
		d.target = d.selected
		if k == '/' {
			d.prompt = "Filter"
			d.setText(d.filter)
			return nil, false
		}
		if reason := d.writeRestriction(); reason != "" {
			d.notice = reason
			return nil, false
		}
		if k == 's' {
			d.prompt = "Submit TOML or @template"
			return nil, false
		}
		if d.selected == "" {
			return nil, false
		}
		if j := d.view.Jobs[d.selected]; j == nil || j.Result != "" {
			d.notice = "Job is closed"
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

// Escape sequences can arrive in more than one read over SSH. Treat a
// solitary Esc as a key, without ever feeding arrow bytes into a prompt.
func terminalKey(reader *bufio.Reader, fd int) (rune, error) {
	k, _, err := reader.ReadRune()
	if err != nil || k != 27 {
		return k, err
	}
	var seq []byte
	for len(seq) < 12 {
		if reader.Buffered() == 0 {
			if n, _ := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 45); n <= 0 {
				return 27, nil
			}
		}
		b, err := reader.ReadByte()
		if err != nil {
			return 27, nil
		}
		if len(seq) == 0 && b != '[' && b != 'O' {
			reader.UnreadByte()
			return 27, nil
		}
		seq = append(seq, b)
		if len(seq) > 1 && b >= 0x40 && b <= 0x7e {
			break
		}
	}
	switch string(seq) {
	case "[Z":
		return keyBackTab, nil
	case "[A", "OA":
		return keyUp, nil
	case "[B", "OB":
		return keyDown, nil
	case "[C", "OC":
		return keyRight, nil
	case "[D", "OD":
		return keyLeft, nil
	case "[5~":
		return keyPgUp, nil
	case "[6~":
		return keyPgDown, nil
	case "[3~":
		return keyDelete, nil
	case "[H", "OH", "[1~", "[7~":
		return keyHome, nil
	case "[F", "OF", "[4~", "[8~":
		return keyEnd, nil
	}
	return 0, nil
}

func tui(c *api.Client, node, home string, out io.Writer, start dashboardTab) error {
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
	// Request a single key at a time. Editor launches originate from that
	// key, so there is no background read competing with the child.
	keys := make(chan rune, 1)
	readNext := make(chan struct{}, 1)
	reading := false
	reader := bufio.NewReader(os.Stdin)
	go func() {
		defer close(keys)
		for {
			select {
			case <-ctx.Done():
				return
			case <-readNext:
			}
			k, err := terminalKey(reader, fd)
			if err != nil {
				return
			}
			select {
			case keys <- k:
			case <-ctx.Done():
				return
			}
		}
	}()
	type update struct {
		st      api.Status
		members map[string]cluster.Participant
		err     error
	}
	views := make(chan update, 1)
	logs := make(chan logReply, 1)
	var stopLog context.CancelFunc
	type notification struct {
		message string
		failed  bool
	}
	notifications := make(chan notification, 1)
	results := make(chan commandResult, 1)
	d := dashboard{tab: start, home: home, offline: "connecting", color: os.Getenv("NO_COLOR") == ""}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	resize := make(chan os.Signal, 1)
	signal.Notify(resize, syscall.SIGWINCH)
	defer signal.Stop(resize)
	var noticeUntil time.Time
	var screen terminalScreen
	polling := false
	refresh := func() {
		if polling {
			return
		}
		polling = true
		known := d.view.Endpoints
		haveRoles := d.members != nil
		go func() {
			var u update
			short, stop := context.WithTimeout(ctx, 3*time.Second)
			defer stop()
			u.err = c.Call(short, node, "/v1/status", nil, &u.st)
			// Older daemons expose roles through the network directory only.
			if u.st.Members != nil {
				u.members = u.st.Members
			} else if u.err == nil && (!haveRoles || !maps.Equal(known, u.st.Endpoints)) {
				var members map[string]cluster.Participant
				if err := c.Call(short, node, "/v1/network", nil, &members); err == nil {
					u.members = members
				}
			}
			views <- u
		}()
	}
	refresh()
	for {
		if d.draft != nil && d.draft.wantEdit {
			reader.Reset(os.Stdin)
			if err := d.runEditor(ctx, fd, prev, out); err != nil {
				return err
			}
			screen = terminalScreen{}
			noticeUntil = time.Now().Add(6 * time.Second)
			refresh()
		}
		if b := d.command; b != nil && b.pending != nil {
			args := b.pending
			b.pending = nil
			width, _, _ := term.GetSize(fd)
			inner := commandPanelWidth(width-1) - 4
			go func() { results <- dashboardCommand(ctx, home, node, args, inner) }()
		}
		if view := d.currentLog(); view != nil && view.pending {
			if stopLog != nil {
				stopLog()
			}
			view.pending = false
			view.status = "Loading…"
			stopLog = view.start(ctx, c, logs)
		} else if view == nil && stopLog != nil {
			stopLog()
			stopLog = nil
		}
		w, h, _ := term.GetSize(fd)
		if err := screen.draw(out, d.frame(w, h), w, h); err != nil {
			return err
		}
		if !reading {
			readNext <- struct{}{}
			reading = true
		}
		select {
		case <-ctx.Done():
			return nil
		case <-resize:
			screen = terminalScreen{}
		case result := <-results:
			d.finishCommand(result)
			if d.tab == templatesTab {
				d.reloadTemplates()
			}
			refresh()
		case reply := <-logs:
			if view := d.currentLog(); view == reply.view {
				view.status = ""
				if reply.err != nil {
					view.status = reply.err.Error()
				} else {
					view.data = reply.data
				}
			}
		case now := <-ticker.C:
			if !d.busy && now.After(noticeUntil) {
				d.notice = ""
			}
			refresh()
		case u := <-views:
			polling = false
			if u.err != nil {
				d.failedRefresh(u.err)
			} else {
				if u.members != nil || !maps.Equal(d.view.Endpoints, u.st.Endpoints) {
					d.members = u.members
				}
				d.recordSamples(u.st)
				d.view = u.st
				if d.currentLog() != nil && d.writeRestriction() != "" {
					d.menu = nil
				}
				d.observeDispatch(time.Now())
				d.offline = ""
			}
		case msg := <-notifications:
			d.busy = false
			d.notice = msg.message
			if b := d.draft; b != nil && b.sending {
				if msg.failed {
					b.sending = false
					b.problem = msg.message
				} else {
					d.draft = nil
					if b.descriptionID == "" {
						d.menu = nil
						d.switchTab(jobsTab)
					}
				}
			}
			noticeUntil = time.Now().Add(6 * time.Second)
			refresh()
		case k, ok := <-keys:
			reading = false
			oldNotice := d.notice
			a, quit := d.input(k)
			if d.notice != oldNotice {
				noticeUntil = time.Now().Add(6 * time.Second)
			}
			if quit || !ok {
				return nil
			}
			if reason := d.writeRestriction(); a != nil && reason != "" {
				// Access may have changed while a confirmation dialog was open.
				d.notice = reason
				noticeUntil = time.Now().Add(6 * time.Second)
				a = nil
			}
			if a != nil {
				d.busy = true
				d.notice = "Sending " + a.Kind + "…"
				go func() {
					if a.Node != nil {
						if err := c.Call(ctx, node, "/v1/actions", a, &struct{}{}); err != nil {
							notifications <- notification{err.Error(), true}
						} else {
							notifications <- notification{message: "Saved settings for " + a.Node.ID}
						}
						return
					}
					var j control.Job
					if err := c.Call(ctx, node, "/v1/actions", a, &j); err != nil {
						notifications <- notification{err.Error(), true}
						return
					}
					if a.Kind == "describe" {
						notifications <- notification{message: "Saved description for " + j.Spec.Name}
						return
					}
					notifications <- notification{message: cell(a.Kind, 9) + "accepted   " + j.ID}
				}()
			}
		}
	}
}
