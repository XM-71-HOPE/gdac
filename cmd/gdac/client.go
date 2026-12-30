package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/domain"
	"gdac/internal/local"
	"gdac/internal/scheduler"
)

func initialize(args []string, out io.Writer) error {
	f := flag.NewFlagSet("init", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	role := f.String("role", "", "initial voting node: compute (default) or voter")
	id := f.String("id", "local", "initial node ID")
	host := f.String("my-host", "", "hostname or IP address other nodes use to reach this node")
	legacy := f.String("host", "", "legacy alias for --my-host")
	pending := f.Bool("join", false, "initialize for enrollment only")
	root := f.String("dir", config.Root(), "new deployment directory")
	topology := f.String("topology", "", "path to a JSON machine list")
	virtual := f.String("virtual", "", "single simulated GPU capacity (e.g. 16GiB)")
	port := f.Int("port", 9870, "first of three local ports")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *legacy != "" {
		if *host != "" {
			return errors.New("choose either --my-host or --host")
		}
		*host = *legacy
	}
	if *host != "" && !cluster.ValidHost(*host) {
		return errors.New("expected a hostname or IP address for --my-host")
	}
	if *root == "" || f.NArg() != 0 || *topology != "" && (*virtual != "" || *role != "" || *host != "") {
		return errors.New("usage: gdac init [--dir NEW_DIR] [--my-host HOST] [--role compute|voter] [--virtual 16GiB | --topology FILE | --join]")
	}
	if *pending {
		if *role != "" || *topology != "" || *virtual != "" || *id != "local" || *port != 9870 {
			return errors.New("node settings come from the invitation")
		}
		if err := initJoin(*root, *host); err != nil {
			return err
		}
		fmt.Fprintln(out, "Ready for gdac network join in", *root)
		return nil
	}
	if *role != "" && !cluster.Role(*role).Votes() {
		return errors.New("initial node role must be compute or voter")
	}
	if *host == "" {
		*host = "127.0.0.1"
	}
	nodes := []config.Machine{{Role: cluster.Role(*role), ID: *id, Host: *host, Port: *port}}
	if err := virtualGPU(&nodes[0], *virtual); err != nil {
		return err
	}
	if *topology != "" {
		b, err := os.ReadFile(*topology)
		if err != nil {
			return err
		}
		nodes, err = config.ParseMachines(b)
		if err != nil {
			return err
		}
	}
	if err := config.Bootstrap(*root, nodes); err != nil {
		return err
	}
	if len(nodes) == 1 {
		if err := local.Write(filepath.Join(*root, "local.json"), nodes[0].ID); err != nil {
			return err
		}
	}
	if v := terminalReport(out); v != nil {
		v.heading("Initialized " + counted(len(nodes), "node"))
		v.fields([2]string{"Nodes", filepath.Join(*root, "nodes")}, [2]string{"Client", filepath.Join(*root, "client")})
		v.line(2, "33", "Keep offline/ private. Store "+filepath.Join(*root, "recovery.code")+" separately.")
		if len(nodes) == 1 {
			v.startHint(filepath.Join(*root, "nodes", nodes[0].ID))
		}
		return nil
	}
	fmt.Fprintf(out, "Created %d node directories in %s/nodes. Keep %s/offline private.\n", len(nodes), *root, *root)
	fmt.Fprintf(out, "Client directory: %s/client\nStore %s/recovery.code separately.\n", *root, *root)
	return nil
}

type commonOptions struct {
	explicitDir bool
	via         string
	explicitVia bool
	dir         string
	json        bool
	request     string
	fromTUI     bool
	showVersion bool
}

func (o commonOptions) remote(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if args[0] == "invite" {
		return o.invite(ctx, args[1:], in, out)
	}
	if o.fromTUI && args[0] == "tui" {
		return errors.New("already in the dashboard")
	}
	args, mode, err := reportOptions(args, o.json)
	if err != nil {
		return err
	}
	v := terminalReport(out)
	if mode != fullReport && v == nil {
		v = &report{Writer: out}
	}
	switch args[0] {
	case "templates":
		if len(args) != 1 {
			return errors.New("usage: gdac template list [--short | --shortstat]")
		}
		if mode != fullReport {
			names, err := templateNames(o.dir)
			if err != nil {
				return err
			}
			v.templates(o.dir, names, mode)
			return nil
		}
		return listTemplates(o.dir, o.json, out)
	case "new", "template":
		return o.author(ctx, args, in, out)
	case "describe":
		if len(args) == 2 {
			return o.author(ctx, args, in, out)
		}
		if len(args) != 3 {
			return errors.New("usage: gdac describe JOB [TEXT]")
		}
		if err := domain.ValidateDescription(args[2]); err != nil {
			return err
		}
	}
	switch args[0] {
	case "gc", "forget", "link", "import", "transfer", "verify", "unlink", "pin", "unpin", "allow-auto", "storage", "inspect", "rm", "prune":
		return o.storage(ctx, args, in, out)
	case "status", "job", "jobs", "nodes":
		return o.inspect(ctx, args, out, mode)
	case "node":
		if len(args) == 2 {
			return o.inspect(ctx, args, out, mode)
		}
	}
	c, err := api.Open(o.dir)
	if err != nil {
		return diagnostic.Wrap("client_not_configured", err)
	}
	switch args[0] {
	case "node":
		return nodePolicy(ctx, c, o, args, out)
	case "recover":
		return recoverClient(ctx, c, o, args[1:], in, out)
	case "access":
		if len(args) != 3 || !cluster.Access(args[2]).Valid() {
			return errors.New("usage: gdac network access NODE none|viewer|operator|admin")
		}
		var nodes map[string]cluster.Participant
		if err := c.Call(ctx, o.via, "/v1/access", config.ChangeAccess{Node: args[1], Access: cluster.Access(args[2])}, &nodes); err != nil {
			return err
		}
		if o.json {
			return printJSON(out, nodes[args[1]])
		}
		if v != nil {
			v.receipt("Updated "+args[1], [2]string{"Access", string(nodes[args[1]].Access)})
			return nil
		}
		fmt.Fprintf(out, "%s  %s\n", args[1], nodes[args[1]].Access)
		return nil
	case "network", "remove", "forget-node":
		var nodes map[string]cluster.Participant
		if args[0] == "network" {
			if len(args) != 1 {
				return errors.New("usage: gdac network list [--short | --shortstat]")
			}
			if err := c.Call(ctx, o.via, "/v1/network", nil, &nodes); err != nil {
				return err
			}
		} else if args[0] == "forget-node" {
			target, err := o.confirmForget(args[1:], in, out)
			if err != nil {
				return err
			}
			if err := c.Call(ctx, o.via, "/v1/forget", target, &nodes); err != nil {
				return err
			}
			if !o.json {
				fmt.Fprintf(out, "Forgot %s (%s). Old processes may still run. No files were deleted.\n", target, nodes[target].Phase)
				return nil
			}
		} else {
			if len(args) != 2 {
				return errors.New("usage: gdac network remove NODE")
			}
			if err := c.Call(ctx, o.via, "/v1/remove", args[1], &nodes); err != nil {
				return err
			}
		}
		if o.json {
			return printJSON(out, nodes)
		}
		if v != nil {
			if args[0] == "remove" {
				v.receipt("Retirement requested for "+args[1], [2]string{"State", nodes[args[1]].Phase})
				v.hint("local files are retained")
			} else {
				v.network(nodes, mode)
			}
			return nil
		}
		for _, id := range slices.Sorted(maps.Keys(nodes)) {
			p := nodes[id]
			role := p.Kind()
			fmt.Fprintf(out, "%s  %s  %s  %s  %s\n", id, role, p.Phase, p.Access, p.API)
		}
		return nil
	case "snapshot":
		if len(args) != 1 {
			return errors.New("usage: gdac snapshot")
		}
		var snap scheduler.Snapshot
		if err := c.Call(ctx, o.via, "/v1/snapshot", nil, &snap); err != nil {
			return err
		}
		return printJSON(out, snap)
	case "tui":
		start := jobsTab
		if len(args) == 2 && args[1] == "--overview" {
			start = overviewTab
		} else if len(args) != 1 {
			return errors.New("usage: gdac tui [--overview]")
		}
		return tui(c, o.via, o.dir, out, start)
	case "package-export", "job-export":
		return o.export(ctx, c, args, out)
	case "fetch", "logs":
		var st api.Status
		if err := c.Call(ctx, o.via, "/v1/status", nil, &st); err != nil {
			return err
		}
		if args[0] == "fetch" {
			if len(args) != 3 {
				return errors.New("usage: gdac fetch JOB NEW_DIR")
			}
			j, err := control.ResolveJob(st.Jobs, args[1])
			if err != nil {
				return err
			}
			if j.Latest() == nil {
				return errors.New("no job output")
			}
			if err := c.Fetch(ctx, j.Latest().Node, j.ID, args[2]); err != nil {
				return err
			}
			if o.json {
				return printJSON(out, map[string]string{"job_id": j.ID, "directory": args[2]})
			}
			if v != nil {
				v.receipt("Fetched "+shortID(st.Jobs, j.ID), [2]string{"To", args[2]})
				return nil
			}
			fmt.Fprintf(out, "Fetched %s to %s\n", j.ID, clean(args[2]))
			return nil
		}
		return logs(ctx, c, st, args[1:], out)
	}
	a := control.Action{Kind: args[0], RequestID: o.request}
	switch a.Kind {
	case "publish":
		if len(args) != 4 {
			return errors.New("usage: gdac job publish JOB SUBDIR NAME@VERSION")
		}
		a.Job, a.Output, a.Ref = args[1], args[2], args[3]
	case "retry-publish", "abandon-publish":
		if len(args) != 3 {
			return fmt.Errorf("usage: gdac job %s JOB NAME@VERSION", a.Kind)
		}
		a.Job, a.Ref = args[1], args[2]
	case "submit", "check":
		if len(args) < 2 {
			return errors.New("expected a job TOML file")
		}
		var file string
		var details bool
		var opts domain.Spec
		var name, description *string
		for i := 1; i < len(args); i++ {
			option, value, inline := strings.Cut(args[i], "=")
			if option == "--publish" {
				if !inline {
					i++
					if i == len(args) {
						return errors.New("expected --publish NAME@VERSION=SUBDIR")
					}
					value = args[i]
				}
				ref, path, ok := strings.Cut(value, "=")
				if !ok {
					return errors.New("expected --publish NAME@VERSION=SUBDIR")
				}
				if err := domain.ValidateOutput(ref, path); err != nil {
					return err
				}
				if opts.Publish == nil {
					opts.Publish = map[string]string{}
				}
				if _, dup := opts.Publish[ref]; dup {
					return fmt.Errorf("duplicate publication %s", ref)
				}
				opts.Publish[ref] = path
				continue
			}
			if option == "--name" || option == "--description" {
				target := &name
				if option == "--description" {
					target = &description
				}
				if *target != nil || !inline && i+1 == len(args) {
					return fmt.Errorf("expected one %s value", option)
				}
				if !inline {
					i++
					value = args[i]
				}
				*target = &value
				continue
			}
			switch args[i] {
			case "--exclusive", "--exclusive-node":
				scope := domain.ExclusiveGPU
				if args[i] == "--exclusive-node" {
					scope = domain.ExclusiveNode
				}
				if old := opts.Requires.GPU.Exclusive; old != "" && old != scope {
					return diagnostic.Errorf("conflicting_options", "choose either --exclusive or --exclusive-node")
				}
				opts.Requires.GPU.Exclusive = scope
			case "--details":
				if args[0] != "check" {
					return errors.New("--details is only for check")
				}
				details = true
			case "--auto-transfer":
				opts.AutoTransfer = true
			case "--require", "--when":
				if i+1 >= len(args) {
					return fmt.Errorf("%s needs a job condition", args[i])
				}
				if args[i] == "--require" {
					opts.Require = append(opts.Require, args[i+1])
				} else {
					opts.When = append(opts.When, args[i+1])
				}
				i++
			default:
				if strings.HasPrefix(args[i], "-") || file != "" {
					return fmt.Errorf("unexpected argument %q", args[i])
				}
				file = args[i]
			}
		}
		if file == "" {
			return errors.New("expected a job TOML file or @template")
		}
		b, err := jobFile(o.dir, file)
		if err != nil {
			return err
		}
		spec, err := domain.ParseNamedSpec(b, name)
		if err != nil {
			return diagnostic.Wrap("invalid_spec", err)
		}
		if description != nil {
			if err := domain.ValidateDescription(*description); err != nil {
				return err
			}
			spec.Description = *description
		}
		if opts.Requires.GPU.Exclusive != "" {
			spec.Requires.Exclusive = opts.Requires.GPU.Exclusive
			spec.Requires.GPU.Exclusive = ""
		}
		for ref, path := range opts.Publish {
			if spec.Publish == nil {
				spec.Publish = map[string]string{}
			}
			if _, dup := spec.Publish[ref]; dup {
				return fmt.Errorf("duplicate publication %s", ref)
			}
			spec.Publish[ref] = path
		}
		spec.AutoTransfer = spec.AutoTransfer || opts.AutoTransfer
		spec.Require = append(spec.Require, opts.Require...)
		spec.When = append(spec.When, opts.When...)
		a.Kind, a.Spec = "submit", &spec
		if args[0] == "check" {
			return o.check(ctx, c, a, details, out)
		}
	case "describe":
		a.Job, a.Description = args[1], args[2]
	case "rename":
		if len(args) != 3 {
			return errors.New("usage: gdac rename JOB NAME")
		}
		a.Job, a.Name = args[1], args[2]
	case "priority", "preemptible", "can-preempt":
		if len(args) != 3 {
			return fmt.Errorf("usage: gdac %s JOB VALUE", args[0])
		}
		a.Kind, a.Job = "policy", args[1]
		if args[0] == "priority" {
			p := domain.Priority(0)
			if err := p.UnmarshalText([]byte(args[2])); err != nil {
				return err
			}
			a.Priority = &p
		} else {
			b, err := strconv.ParseBool(args[2])
			if err != nil {
				return err
			}
			if args[0] == "preemptible" {
				a.Preemptible = &b
			} else {
				a.CanPreempt = &b
			}
		}
	case "pause", "resume", "cancel", "retry-cancel", "kill", "retry":
		if len(args) != 2 {
			return fmt.Errorf("usage: gdac %s JOB", args[0])
		}
		a.Job = args[1]
	default:
		return fmt.Errorf("unknown command %q. See gdac help", args[0])
	}
	return o.action(ctx, c, a, out)
}

func (o commonOptions) action(ctx context.Context, c *api.Client, a control.Action, out io.Writer) error {
	var j control.Job
	if err := c.Call(ctx, o.via, "/v1/actions", a, &j); err != nil {
		return &requestError{err, a.RequestID}
	}
	if o.json {
		return printJSON(out, j)
	}
	if v := terminalReport(out); v != nil {
		v.action(a, &j)
		return nil
	}
	fmt.Fprintf(out, "%s  %s  %s\n", j.ID, clean(j.Spec.Name), j.Status())
	if j.Intent == control.Cancel && j.Suspended() {
		fmt.Fprintln(out, "Cancellation requires resuming on the original device. The job is still open.")
	}
	return nil
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Embed the raw attempts alongside the state currently visible to the operator.
type jobRow struct {
	*control.Job
	State  string `json:"state"`
	Node   string `json:"node,omitempty"`
	Reason string `json:"reason,omitempty"`
}

func observedJob(st api.Status, j *control.Job) jobRow {
	node, state, reason := jobLine(st, j)
	if j.Latest() == nil {
		node = ""
	}
	return jobRow{j, state, node, reason}
}

// Only the fleet overview and node views need the separate role directory.
func (o commonOptions) inspect(ctx context.Context, args []string, out io.Writer, mode reportMode) error {
	verb := args[0]
	var opts listOptions
	if verb == "jobs" || verb == "nodes" {
		var err error
		opts, err = parseList(args, o.json)
		if err != nil {
			return err
		}
		mode = opts.mode
	}
	if verb == "job" && len(args) != 2 {
		return errors.New("usage: gdac job JOB")
	}
	if verb == "status" && len(args) > 2 {
		return errors.New("usage: gdac status [JOB | --short | --shortstat]")
	}
	c, err := api.Open(o.dir)
	if err != nil {
		return diagnostic.Wrap("client_not_configured", err)
	}
	var d dashboard
	if err = c.Call(ctx, o.via, "/v1/status", nil, &d.view); err != nil {
		return err
	}
	st := d.view
	r := terminalReport(out)
	if r == nil {
		r = &report{Writer: out}
	}
	switch {
	case verb == "job" || verb == "status" && len(args) == 2:
		j, err := control.ResolveJob(st.Jobs, args[1])
		if err != nil {
			return err
		}
		if o.json {
			return printJSON(out, observedJob(st, j))
		}
		r.job(st, j)
	case verb == "jobs":
		ids := opts.job.ids(st, opts.search, time.Now().UnixMilli())
		if o.json {
			jobs := make([]jobRow, 0, len(ids))
			for _, id := range ids {
				jobs = append(jobs, observedJob(st, st.Jobs[id]))
			}
			return printJSON(out, jobs)
		}
		r.jobs(st, ids, mode)
	case verb == "status" && o.json:
		return printJSON(out, st)
	default:
		d.members = st.Members
		if d.members == nil {
			err = c.Call(ctx, o.via, "/v1/network", nil, &d.members)
		}
		if err != nil {
			return err
		}
		switch verb {
		case "status":
			r.overview(&d, mode, time.Now().UnixMilli())
		case "nodes":
			nodes := d.nodeRows(opts.node)
			if o.json {
				return printJSON(out, nodes)
			}
			r.nodes(nodes, mode)
		case "node":
			n, err := d.nodeDetail(args[1])
			if err != nil {
				return err
			}
			if o.json {
				return printJSON(out, n)
			}
			r.node(st, n)
		}
	}
	return nil
}

func nodeHealth(st api.Status, id string) api.NodeHealth {
	if _, ok := st.Fleet[id]; !ok {
		return api.NodeHealth{Presence: "offline"}
	}
	h := st.Health[id]
	if h.Presence == "" {
		// Older servers expose registrations but cannot confirm a heartbeat.
		return api.NodeHealth{Presence: "unconfirmed"}
	}
	return h
}

func progress(st api.Status, j *control.Job) string {
	if a := j.Latest(); a != nil && nodeHealth(st, a.Node).Presence == "online" {
		if p := st.Fleet[a.Node].Progress[a.ID]; p != "" {
			return clean(p)
		}
	}
	return "unknown"
}
func usage(g domain.GPU) string {
	if g.Utilization == nil {
		return "unknown"
	}
	return fmt.Sprintf("%d%%", *g.Utilization)
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
}

func logs(ctx context.Context, c *api.Client, st api.Status, args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New("usage: gdac logs JOB [COMMAND_ID]")
	}
	j, err := control.ResolveJob(st.Jobs, args[0])
	if err != nil {
		return err
	}
	if j.Latest() == nil {
		return errors.New("job has no attempts")
	}
	node, id := j.Latest().Node, j.Latest().Main.ID
	if len(args) == 2 {
		id = ""
		for _, a := range j.Attempts {
			for _, op := range a.Commands() {
				if op.ID == args[1] {
					id, node = op.ID, a.Node
				}
			}
		}
		if id == "" {
			return errors.New("unknown command for this job")
		}
	}
	var offset int64
	for {
		var result api.Log
		if err := c.Call(ctx, node, fmt.Sprintf("/v1/logs/%s?offset=%d", id, offset), nil, &result); err != nil {
			return err
		}
		if _, err := out.Write(result.Data); err != nil {
			return err
		}
		if result.Next <= offset || len(result.Data) < 64<<10 {
			return nil
		}
		offset = result.Next
	}
}

func jobLine(st api.Status, j *control.Job) (string, string, string) {
	id := j.ID
	node, state, why := "-", j.Status(), st.Plan.Waiting[id]
	if j.Problem != "" {
		why = j.Problem
	}
	if a := j.Latest(); a != nil {
		node = a.Node
		if wait := a.InterruptWait(); wait != "" && why == "" {
			why = wait
		}
		if !a.Released && j.Result == "" {
			switch nodeHealth(st, node).Presence {
			case "offline":
				state, why = "unknown", "node offline"
			case "unconfirmed":
				state, why = "unknown", "node heartbeat unconfirmed"
			}
		}
		if a.Uncertain != "" && !a.Forgotten {
			why = a.Uncertain
		}
		if a.OnFailure != nil && a.OnFailure.Done() && !a.OnFailure.OK() {
			why += " (failure hook failed)"
		}
	}

	return node, state, why
}

func shortID(jobs map[string]*control.Job, id string) string {
	if len(id) != 32 {
		return id
	}
	for i := 8; i < len(id); i++ {
		if j, err := control.ResolveJob(jobs, id[:i]); err == nil && j.ID == id {
			return id[:i]
		}
	}
	return id
}
