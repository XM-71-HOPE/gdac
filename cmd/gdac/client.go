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
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func initialize(args []string, out io.Writer) error {
	f := flag.NewFlagSet("init", flag.ContinueOnError)
	f.SetOutput(out)
	root := f.String("dir", "", "new deployment directory")
	topology := f.String("topology", "", "path to a JSON machine list")
	virtual := f.String("virtual", "", "single simulated GPU capacity (e.g. 16GiB)")
	port := f.Int("port", 9870, "first of three local ports")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *root == "" || f.NArg() != 0 || *topology != "" && *virtual != "" {
		return errors.New("usage: gdac init --dir NEW_DIR [--virtual 16GiB | --topology FILE]")
	}
	nodes := []config.Machine{{ID: "local", Host: "127.0.0.1", Port: *port}}
	if *virtual != "" {
		var size domain.Bytes
		if err := size.UnmarshalText([]byte(*virtual)); err != nil || size == 0 {
			return errors.New("invalid virtual GPU capacity")
		}
		nodes[0].Virtual = true
		nodes[0].Hardware = scheduler.Node{RAM: 64 * domain.GiB, Concurrent: true, GPUs: []domain.GPU{{UUID: "virtual-0", Name: "gpu0", Model: "simulated", VRAM: size}}}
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
	fmt.Fprintf(out, "Created %d node directories in %s/nodes. Keep %s/offline private.\n", len(nodes), *root, *root)
	fmt.Fprintf(out, "Client directory: %s/client\n", *root)
	return nil
}

type commonOptions struct {
	node    string
	dir     string
	json    bool
	request string
}

func remote(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("gdac", flag.ContinueOnError)
	flags.SetOutput(out)
	var o commonOptions
	flags.StringVar(&o.dir, "dir", os.Getenv("GDAC_HOME"), "client credentials directory")
	flags.StringVar(&o.node, "node", "", "API endpoint to contact")
	flags.BoolVar(&o.json, "json", false, "print JSON")
	flags.StringVar(&o.request, "request-id", config.ID(), "idempotency key")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if len(args) == 0 {
		return errors.New("missing command")
	}
	ctx := context.Background()
	c, err := api.Open(o.dir)
	if err != nil {
		return err
	}
	switch args[0] {
	case "gc", "link", "import", "transfer", "verify", "unlink", "pin", "allow-auto", "storage", "prune":
		return storage(ctx, c, o.node, args, out)
	case "templates":
		if len(args) != 1 {
			return errors.New("usage: gdac templates")
		}
		return listTemplates(o.dir, o.json, out)
	case "tui":
		return tui(c, o.node, o.dir, out)
	case "fetch", "status", "logs":
		var st api.Status
		if err := c.Call(ctx, o.node, "/v1/status", nil, &st); err != nil {
			return err
		}
		if args[0] == "fetch" {
			if len(args) != 3 {
				return errors.New("usage: gdac fetch JOB NEW_DIR")
			}
			j := st.Jobs[args[1]]
			if j == nil || j.Latest() == nil {
				return errors.New("no job output")
			}
			if err := c.Fetch(ctx, j.Latest().Node, j.ID, args[2]); err != nil {
				return err
			}
			fmt.Fprintf(out, "Fetched %s to %s\n", j.ID, clean(args[2]))
			return nil
		}
		if args[0] == "logs" {
			return logs(ctx, c, st, args[1:], out)
		}
		if len(args) > 2 {
			return errors.New("usage: gdac status [JOB]")
		}
		if len(args) == 2 {
			j := st.Jobs[args[1]]
			if j == nil {
				return errors.New("unknown job")
			}
			if o.json {
				return printJSON(out, j)
			}
			st.Jobs = map[string]*control.Job{j.ID: j}
		}
		if o.json {
			return printJSON(out, st)
		}
		return status(out, st)
	}
	a := control.Action{Kind: args[0], RequestID: o.request}
	switch a.Kind {
	case "submit", "check":
		if len(args) < 2 {
			return errors.New("expected a job TOML file")
		}
		b, err := jobFile(o.dir, args[1])
		if err != nil {
			return err
		}
		spec, err := domain.ParseSpec(b)
		if err != nil {
			return err
		}
		for i := 2; i < len(args); i++ {
			switch args[i] {
			case "--exclusive":
				spec.Requires.GPU.Exclusive = domain.ExclusiveGPU
			case "--exclusive-node":
				spec.Requires.GPU.Exclusive = domain.ExclusiveNode
			case "--auto-transfer":
				spec.AutoTransfer = true
			case "--require", "--when":
				if i+1 >= len(args) {
					return fmt.Errorf("%s needs a job condition", args[i])
				}
				if args[i] == "--require" {
					spec.Require = append(spec.Require, args[i+1])
				} else {
					spec.When = append(spec.When, args[i+1])
				}
				i++
			default:
				return fmt.Errorf("unknown option %q", args[i])
			}
		}
		a.Kind, a.Spec = "submit", &spec
		if args[0] == "check" {
			var report map[string]string
			if err := c.Call(ctx, o.node, "/v1/check", a, &report); err != nil {
				return err
			}
			return printJSON(out, report)
		}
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
	var j control.Job
	if err := c.Call(ctx, o.node, "/v1/actions", a, &j); err != nil {
		return fmt.Errorf("%w (request ID %s)", err, o.request)
	}
	if o.json {
		return printJSON(out, j)
	}
	fmt.Fprintf(out, "%s  %s  %s\n", j.ID, j.Spec.Name, j.Status())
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

func status(out io.Writer, st api.Status) error {
	fmt.Fprintf(out, "Scheduler: %s (term %d)\n", st.Leader, st.Term)
	for _, id := range slices.Sorted(maps.Keys(st.Fleet)) {
		n := st.Fleet[id].Hardware
		fmt.Fprintf(out, "%s: %d GPU(s)  %s RAM  %s\n", id, len(n.GPUs), n.RAM, clean(n.Unavailable))
		for _, g := range n.GPUs {
			fmt.Fprintf(out, "  %s  %s  %s VRAM  %s committed  GPU usage %s\n", clean(g.UUID), clean(g.Model), g.VRAM, st.Plan.Nodes[id].Peak.VRAM[g.UUID], usage(g))
		}
	}
	t := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "JOB\tNAME\tPRIORITY\tSTATUS\tNODE\tPROGRESS\tDETAIL")
	ids := slices.Sorted(maps.Keys(st.Jobs))
	slices.SortFunc(ids, func(x, y string) int { return st.Jobs[x].Rank.Compare(st.Jobs[y].Rank) })
	for _, id := range ids {
		j := st.Jobs[id]
		node, state, why := jobLine(st, j)
		p, _ := json.Marshal(j.Priority)
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", id, clean(j.Spec.Name), p, state, node, progress(st, j), clean(why))
	}
	return t.Flush()
}

func progress(st api.Status, j *control.Job) string {
	if a := j.Latest(); a != nil {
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
	j := st.Jobs[args[0]]
	if j == nil || j.Latest() == nil {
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
		if _, online := st.Fleet[node]; !online && !a.Released && j.Result == "" {
			state, why = "unknown", "node offline"
		}
		if a.Uncertain != "" {
			why = a.Uncertain
		}
		if a.OnFailure != nil && a.OnFailure.Done() && !a.OnFailure.OK() {
			why += " (failure hook failed)"
		}
	}

	return node, state, why
}
