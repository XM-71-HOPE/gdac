package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
)

// The zero value is the live queue. An empty sort follows the scope:
// priority and FIFO for open work, most recently closed first for history.
type jobQuery struct {
	scope, state, node string
	since              time.Duration
	sort, order        string
	limit              int
}

const recentWindow = 24 * time.Hour

var openStates = []string{"running", "queued", "starting", "paused", "preempted", "interrupting", "cancelling", "finalizing", "unknown"}
var closedStates = []string{"failed", "succeeded", "cancelled"}
var jobSorts = []string{"", "priority", "submitted", "closed"}
var jobOrders = []string{"", "desc", "asc"}

func windowDuration(value string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 32)
		if err == nil {
			value = strconv.FormatUint(n*24, 10) + "h"
		}
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < time.Millisecond {
		return 0, errors.New("expected a positive duration such as 30m, 24h or 7d")
	}
	return d, nil
}

func recent(j *control.Job, now int64, window time.Duration) bool {
	return j.Result != "" && j.ClosedAt > 0 && j.ClosedAt <= now && j.ClosedAt > now-window.Milliseconds()
}

func closedTime(j *control.Job, layout string) string {
	if j.Result == "" {
		return ""
	}
	if j.ClosedAt <= 0 {
		return "unknown"
	}
	return time.UnixMilli(j.ClosedAt).Format(layout)
}

func (q jobQuery) matches(st api.Status, j *control.Job, now int64) bool {
	if q.scope != "all" && (q.scope == "closed") != (j.Result != "") {
		return false
	}
	if q.since != 0 && !recent(j, now, q.since) {
		return false
	}
	if q.node != "" && (j.Latest() == nil || j.Latest().Node != q.node) {
		return false
	}
	if q.state != "" {
		_, state, _ := jobLine(st, j)
		if q.state != state {
			return false
		}
	}
	return true
}

func (q jobQuery) compare(a, b *control.Job) int {
	order := q.sort
	if order == "" {
		if (a.Result == "") != (b.Result == "") {
			if a.Result == "" {
				return -1
			}
			return 1
		}
		if a.Result != "" {
			order = "closed"
		}
	}
	if order == "closed" && (a.ClosedAt > 0) != (b.ClosedAt > 0) {
		// Unknown timestamps stay last, even for ascending order.
		if a.ClosedAt > 0 {
			return -1
		}
		return 1
	}
	var n int
	switch order {
	case "submitted":
		n = cmp.Compare(b.Sequence, a.Sequence)
	case "closed":
		n = cmp.Or(cmp.Compare(b.ClosedAt, a.ClosedAt), cmp.Compare(b.Sequence, a.Sequence))
	default:
		n = cmp.Compare(b.Priority, a.Priority)
		if n == 0 {
			return cmp.Or(cmp.Compare(a.Sequence, b.Sequence), cmp.Compare(a.ID, b.ID))
		}
	}
	if q.order == "asc" {
		n = -n
	}
	return cmp.Or(n, cmp.Compare(a.ID, b.ID))
}

func (q jobQuery) ids(st api.Status, search string, now int64) []string {
	var ids []string
	search = strings.ToLower(search)
	for id, j := range st.Jobs {
		if q.matches(st, j, now) && (search == "" ||
			strings.Contains(strings.ToLower(id), search) ||
			strings.Contains(strings.ToLower(j.Spec.Name), search) ||
			strings.Contains(strings.ToLower(j.Spec.Description), search)) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(x, y string) int { return q.compare(st.Jobs[x], st.Jobs[y]) })
	if q.limit > 0 && len(ids) > q.limit {
		ids = ids[:q.limit]
	}
	return ids
}

type nodeQuery struct{ role, state, presence, readiness string }

type listOptions struct {
	job    jobQuery
	node   nodeQuery
	search string
	mode   reportMode
}

func parseList(args []string, asJSON bool) (listOptions, error) {
	var opts listOptions
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var short, stat, all, closed, open bool
	var since string
	f.BoolVar(&short, "s", false, "")
	f.BoolVar(&short, "short", false, "")
	f.BoolVar(&stat, "shortstat", false, "")
	q := &opts.job
	if args[0] == "jobs" {
		f.BoolVar(&all, "all", false, "")
		f.BoolVar(&all, "a", false, "")
		f.BoolVar(&closed, "closed", false, "")
		f.BoolVar(&open, "open", false, "")
		f.StringVar(&q.state, "state", "", "")
		f.StringVar(&q.node, "node", "", "")
		f.StringVar(&opts.search, "search", "", "")
		f.StringVar(&q.sort, "sort", "", "")
		f.StringVar(&q.order, "order", "", "")
		f.StringVar(&since, "since", "", "")
		f.IntVar(&q.limit, "n", 0, "")
	} else {
		f.StringVar(&opts.node.role, "role", "", "")
		f.StringVar(&opts.node.state, "state", "", "")
		f.StringVar(&opts.node.presence, "presence", "", "")
		f.StringVar(&opts.node.readiness, "readiness", "", "")
	}
	if err := f.Parse(args[1:]); err != nil {
		return opts, err
	}
	if f.NArg() != 0 {
		return opts, fmt.Errorf("unexpected argument %q. See gdac help %s", f.Arg(0), args[0])
	}
	if short && stat || asJSON && (short || stat) {
		return opts, errors.New("choose one of --json, --short or --shortstat")
	}
	if short {
		opts.mode = shortReport
	}
	if stat {
		opts.mode = statReport
	}
	var bad string
	f.Visit(func(v *flag.Flag) {
		if v.Value.String() == "" || v.Name == "n" && q.limit < 1 {
			bad = v.Name
		}
	})
	if bad != "" {
		return opts, fmt.Errorf("invalid value for -%s. See gdac help %s", bad, args[0])
	}
	if args[0] == "nodes" {
		if !slices.Contains([]string{"", "compute", "worker", "voter", "entry"}, opts.node.role) {
			return opts, errors.New("choose compute, worker, voter or entry for --role")
		}
		if !slices.Contains([]string{"", "ready", "online", "offline", "unavailable", "unconfirmed"}, opts.node.state) {
			return opts, errors.New("choose ready, online, unconfirmed, offline or unavailable for --state")
		}
		if !slices.Contains([]string{"", "online", "unconfirmed", "offline"}, opts.node.presence) {
			return opts, errors.New("choose online, unconfirmed or offline for --presence")
		}
		if !slices.Contains([]string{"", "ready", "unavailable"}, opts.node.readiness) {
			return opts, errors.New("choose ready or unavailable for --readiness")
		}
		if opts.node.state != "" && (opts.node.presence != "" || opts.node.readiness != "") {
			return opts, errors.New("use --state alone or combine --presence and --readiness")
		}
		return opts, nil
	}
	if all && (open || closed) || closed && open {
		return opts, errors.New("choose one of --open, --closed or --all")
	}
	if !slices.Contains(jobSorts, q.sort) || !slices.Contains(jobOrders, q.order) {
		return opts, errors.New("use --sort priority|submitted|closed and --order asc|desc")
	}
	if since != "" {
		d, err := windowDuration(since)
		if err != nil {
			return opts, err
		}
		q.since = d
	}
	terminal := slices.Contains(closedStates, q.state)
	live := slices.Contains(openStates, q.state)
	if q.state != "" && !terminal && !live {
		return opts, fmt.Errorf("unknown job state %q. See gdac help jobs", q.state)
	}
	if open && terminal {
		return opts, fmt.Errorf("%s is a closed state. Remove --open", q.state)
	}
	if live && closed {
		return opts, fmt.Errorf("%s is an open state. Remove --closed", q.state)
	}
	if q.since > 0 && (open || live) {
		return opts, errors.New("--since requires closed jobs with a closure time")
	}
	if q.sort == "closed" && (open || live) {
		return opts, errors.New("open jobs have no closure time. Use --sort priority or --sort submitted")
	}
	if closed || terminal || q.since > 0 || q.sort == "closed" && !all {
		q.scope = "closed"
	} else if all {
		q.scope = "all"
	}
	return opts, nil
}
