package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"gdac/internal/scheduler"
)

const help = `GDAC Dispatches All Compute

Usage: gdac <command> [options]

  plan    Simulate one scheduling round from a JSON snapshot
  help    Show this help
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "gdac:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		args = []string{"help"}
	}
	switch args[0] {
	case "help", "--help", "-h":
		_, err := fmt.Fprint(out, help)
		return err
	case "plan":
		return simulate(args[1:], in, out)
	default:
		return fmt.Errorf("unknown command %q. See gdac help", args[0])
	}
}

func simulate(args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("plan", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	asJSON := f.Bool("json", false, "print the complete target graph")
	f.Usage = func() {
		fmt.Fprintln(out, "Usage: gdac plan [--json] <snapshot.json|->\nRead a file or stdin (-). No jobs will run.")
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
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
	plan, err := scheduler.Schedule(s)
	if err != nil {
		return err
	}
	if *asJSON {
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
