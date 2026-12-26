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
	"strings"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/scheduler"
)

const help = `GDAC Dispatches All Compute

Usage: gdac [--dir CLIENT_DIR] [--node NODE] [--json] <command> [options]

  init    Create a private deployment [--dir ROOT] or prepare with --join
  start, stop  Manually manage the local daemon [--dir NODE_DIR]
  network  Show membership (network create is an alias for init)
  node    Inspect or edit NODE [sharing|backfill|auto-transfer on|off | labels LIST]
  invite  Issue a private invitation (--id NODE --host IP --out FILE)
          --role compute (default), worker (jobs only), voter (votes only), entry (API only)
  join    Enroll a new installation [--dir ROOT] INVITATION
  remove  Retire NODE without deleting its files
  leave   Retire this local node [--dir NODE_DIR]
  revoke  Revoke a node in the offline deployment (--dir DIR NODE)
  new     Edit and preview a new job [FILE | @TEMPLATE | --from JOB]
          Editor order: GDAC_EDITOR, VISUAL, EDITOR, vi
  templates   List local TOML templates
  template    new|edit|show|remove NAME, copy SOURCE NAME, save JOB NAME
  submit  Submit FILE or @TEMPLATE [--name NAME] [--auto-transfer] [--require JOB:EVENT]
          [--when JOB:running] [--exclusive | --exclusive-node]
  check   Validate a job without submitting or running it
  tui     Open the interactive dashboard [--overview]. Press : for commands
  status  Show current jobs, nodes and waiting reasons
  fetch   Retrieve completed outputs (JOB NEW_DIR)
  logs    Read command output by job ID
  rename  Rename an open job (JOB NAME)
  JOB accepts a full ID, unique prefix or an open job name.
  link, import, verify, unlink, transfer              Manage packages
  storage, pin, allow-auto, prune                      Inspect and clean replicas
  gc      Preview private instance cleanup on a node [--apply]
  pause, resume, cancel, retry-cancel, kill, retry    Control a job
  priority, can-preempt, preemptible                  Change policy

  snapshot  Export the current scheduler input as JSON
  plan    Simulate one scheduling round from a JSON snapshot or --live
  help    Show this help
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "gdac:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	return commonOptions{dir: config.ClientDir()}.run(context.Background(), args, in, out)
}

// The dashboard supplies the same arguments as the standalone CLI, with its
// client directory and gateway as defaults. Never change process-wide flags.
func (o commonOptions) run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		args = []string{"help"}
	}
	switch args[0] {
	case "help", "--help", "-h":
		_, err := fmt.Fprint(out, help)
		return err
	case "revoke":
		if len(args) != 4 || args[1] != "--dir" || args[2] == "" {
			return errors.New("usage: gdac revoke --dir DEPLOYMENT_DIR NODE")
		}
		if err := config.RevokeNode(args[2], args[3]); err != nil {
			return err
		}
		fmt.Fprintln(out, "Updated offline revocation lists. Distribute revoked.der to nodes and clients, then restart daemons. Voter membership is unchanged.")
		return nil
	case "start", "stop":
		return service(args, out)
	case "leave":
		return leave(args[1:], out)
	case "invite":
		return invite(args[1:], out)
	case "join":
		return join(args[1:], out)
	case "network":
		if len(args) > 1 && args[1] == "create" {
			return initialize(args[2:], out)
		}
		return o.remote(ctx, args, in, out)
	case "init":
		return initialize(args[1:], out)
	case "plan":
		return o.simulate(ctx, args[1:], in, out)
	default:
		return o.remote(ctx, args, in, out)
	}
}

func (o commonOptions) simulate(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("plan", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	live := f.Bool("live", false, "read the current scheduler input from GDAC")
	asJSON := f.Bool("json", false, "print the complete target graph")
	f.Usage = func() {
		fmt.Fprintln(out, "Usage: gdac plan [--json] <snapshot.json|-|--live>\nRead the network, a file or stdin (-). No jobs will run.")
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *live {
		if f.NArg() != 0 {
			return errors.New("choose either --live or a snapshot file")
		}
		c, err := api.Open(o.dir)
		if err != nil {
			return err
		}
		var snap scheduler.Snapshot
		if err := c.Call(ctx, o.node, "/v1/snapshot", nil, &snap); err != nil {
			return err
		}
		return showPlan(out, snap, *asJSON)
	}
	if f.NArg() != 1 {
		return errors.New("plan expects a snapshot file or - for stdin")
	}
	if path := f.Arg(0); path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		in = file
	}
	if in == nil {
		return errors.New("no stdin in the dashboard. Use plan --live or a snapshot file")
	}
	var s scheduler.Snapshot
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return fmt.Errorf("invalid snapshot: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected data after snapshot")
	}
	if s.Nodes == nil {
		return errors.New("snapshot needs a nodes array")
	}
	return showPlan(out, s, *asJSON)
}
func showPlan(out io.Writer, s scheduler.Snapshot, asJSON bool) error {
	plan, err := scheduler.Schedule(s)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(plan)
	}
	var b strings.Builder
	fmt.Fprintln(&b, "Simulation only. No jobs will run.")
	for _, d := range plan.Dispatches {
		for _, victim := range slices.Sorted(maps.Keys(d.Interrupts)) {
			fmt.Fprintf(&b, "Interrupt %s (attempt %s) for %s\n", victim, d.Interrupts[victim], d.Job)
		}
		action := "Start"
		if d.Resume {
			action = "Resume"
		}
		fmt.Fprintf(&b, "%s %s on %s [%s]\n", action, d.Job, d.Node, strings.Join(d.GPUs, ", "))
	}
	for _, id := range slices.Sorted(maps.Keys(plan.Waiting)) {
		fmt.Fprintf(&b, "Wait %s: %s\n", id, plan.Waiting[id])
	}
	for _, id := range slices.Sorted(maps.Keys(plan.Nodes)) {
		n := plan.Nodes[id]
		if n.Blocked != "" {
			fmt.Fprintf(&b, "Blocked %s: %s\n", id, n.Blocked)
		}
		fmt.Fprintf(&b, "Peak commitments on %s: RAM %s", id, n.Peak.RAM)
		for _, gpu := range slices.Sorted(maps.Keys(n.Peak.VRAM)) {
			fmt.Fprintf(&b, ", %s %s", gpu, n.Peak.VRAM[gpu])
		}
		fmt.Fprintln(&b)
	}
	_, err = io.WriteString(out, b.String())
	return err
}
