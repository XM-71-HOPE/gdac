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
	"gdac/internal/buildinfo"
	"gdac/internal/config"
	"gdac/internal/runtime"
	"gdac/internal/scheduler"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "__gdac-isolate" && os.Args[2] == "probe" {
		runtime.HandleHelper()
	}
	os.Exit(execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func execute(args []string, in io.Reader, out, stderr io.Writer) int {
	o := commonOptions{dir: config.ClientDir()}
	err := o.run(context.Background(), args, in, out)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if o.json {
		writeDiagnostic(stderr, err)
	} else if v := terminalReport(stderr); v != nil {
		fmt.Fprintln(v, v.style("1;31", "gdac:")+" "+safeText(err.Error()))
	} else {
		fmt.Fprintln(stderr, "gdac:", err)
	}
	return exitCode(err)
}

func run(args []string, in io.Reader, out io.Writer) error {
	o := commonOptions{dir: config.ClientDir()}
	return o.run(context.Background(), args, in, out)
}

// The dashboard can be connected to a different network than GDAC_ROOT.
// Reject local-only operations before recording them in command history.
func standaloneOnly(args []string) error {
	if len(args) == 0 || len(args) == 2 && helpFlag(args[1]) {
		return nil
	}
	switch args[0] {
	case "runtime-setup", "runtime-check", "allow-unsandboxed":
		return errLocalRuntime
	case "revoke":
		return errors.New("use gdac network revoke --dir ROOT NODE on the signing host outside the TUI")
	}
	return nil
}

// The dashboard supplies the same arguments as the standalone CLI, with its
// client directory and gateway as defaults. Never change process-wide flags.
func (o *commonOptions) run(ctx context.Context, args []string, in io.Reader, out io.Writer) (err error) {
	args, err = o.parseCommand(args)
	if err != nil {
		return err
	}
	if o.showVersion {
		return buildinfo.Write(out, "gdac", o.json)
	}
	if args[0] == "help" {
		return showHelp(out, args[1:])
	}
	if args[0] == "check" {
		defer func() {
			if err != nil {
				err = checkError{err}
			}
		}()
	}
	if o.fromTUI {
		if err := standaloneOnly(args); err != nil {
			return err
		}
	}
	if err := o.validateOptions(args); err != nil {
		return err
	}
	if o.request == "" {
		o.request = config.ID()
	}
	switch args[0] {
	case "runtime-setup", "runtime-check", "allow-unsandboxed":
		return o.localRuntime(ctx, args, out)
	case "node-storage":
		return o.storageUsage(ctx, args[1], out)
	case "roots":
		return o.roots(ctx, args[1:], out)
	case "revoke":
		if len(args) == 2 {
			args = []string{"revoke", "--dir", config.Root(), args[1]}
		}
		if len(args) != 4 || args[1] != "--dir" || args[2] == "" {
			return errors.New("usage: gdac network revoke [--dir DEPLOYMENT_DIR] NODE")
		}
		if err := config.RevokeNode(args[2], args[3]); err != nil {
			return err
		}
		if v := terminalReport(out); v != nil {
			v.receipt("Updated offline revocation lists for " + args[3])
			v.line(2, "33", "Distribute revoked.der to nodes and clients, then restart daemons.")
			v.hint("voter membership is unchanged")
			return nil
		}
		fmt.Fprintln(out, "Updated offline revocation lists. Distribute revoked.der to nodes and clients, then restart daemons. Voter membership is unchanged.")
		return nil
	case "start", "stop":
		return service(args, out)
	case "leave":
		return leave(args[1:], out)
	case "join":
		return join(args[1:], out)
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
	asJSON := f.Bool("json", o.json, "print the complete target graph")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return showHelp(out, []string{"plan"})
		}
		return err
	}
	if o.json && !*asJSON {
		return errors.New("conflicting --json options")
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
		if err := c.Call(ctx, o.via, "/v1/snapshot", nil, &snap); err != nil {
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
	if v := terminalReport(out); v != nil {
		v.plan(plan)
		return nil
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
