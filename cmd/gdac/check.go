package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"gdac/internal/api"
	"gdac/internal/control"
)

// A completed negative check has a useful report, including in the TUI.
// Invalid specifications and failures to get a verdict are distinct.
var (
	errNoMatch      = errors.New("no matching node in the current network")
	errInconclusive = errors.New("check inconclusive: resource information unavailable")
)

type checkError struct{ error }

func (e checkError) Unwrap() error { return e.error }

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var check checkError
	if errors.As(err, &check) && !errors.Is(err, errNoMatch) {
		return 2
	}
	return 1
}

func checkVerdict(p control.PreflightReport) error {
	if p.Nodes == nil {
		return errors.New("missing detailed check report, update gdacd")
	}
	verdict := errNoMatch
	for _, n := range p.Nodes {
		switch n.Result {
		case "ready", "transferable":
			verdict = nil
		case "unknown":
			if verdict != nil {
				verdict = errInconclusive
			}
		case "blocked":
		default:
			return fmt.Errorf("invalid check result %q", n.Result)
		}
	}
	return verdict
}

func (o commonOptions) check(ctx context.Context, c *api.Client, a control.Action, details bool, out io.Writer) error {
	var p control.PreflightReport
	if err := c.Call(ctx, o.node, api.CheckDetails, a, &p); err != nil {
		return err
	}
	result := checkVerdict(p)
	if result != nil && result != errNoMatch && result != errInconclusive {
		return result
	}
	if v := terminalReport(out); v != nil && !o.json && !details {
		v.heading("Job check · " + a.Spec.Name)
		if len(p.Nodes) == 0 {
			v.line(2, "", "No confirmed online compute nodes or workers.")
		}
		var checks []reportRow
		for _, id := range slices.Sorted(maps.Keys(p.Nodes)) {
			n := p.Nodes[id]
			checks = append(checks, row(id, n.Result, n.Reason))
		}
		v.table([]string{"Node", "Result", "Reason"}, checks, true)
		v.description(a.Spec.Description)
		v.hint("idle capacity · dry run only, no job submitted")
	} else {
		var data any = p
		if !details {
			data = p.Messages()
		}
		if err := printJSON(out, data); err != nil {
			return err
		}
	}
	return result
}
