package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"gdac/internal/api"
	"gdac/internal/control"
)

func parseNodeLabels(text string) *[]string {
	labels := []string{}
	if strings.TrimSpace(text) != "" {
		for s := range strings.SplitSeq(text, ",") {
			labels = append(labels, strings.TrimSpace(s))
		}
	}
	return &labels
}

func nodePolicy(ctx context.Context, c *api.Client, o commonOptions, args []string, out io.Writer) error {
	if len(args) != 2 && len(args) != 4 {
		return errors.New("usage: gdac node NODE [sharing|backfill|auto-transfer on|off | labels LIST]")
	}
	id := args[1]
	if len(args) == 2 {
		var st api.Status
		if err := c.Call(ctx, o.node, "/v1/status", nil, &st); err != nil {
			return err
		}
		n, ok := st.Fleet[id]
		if !ok || n.Policy == nil {
			return errors.New("node offline, not an execution node or running an older daemon")
		}
		if o.json {
			return printJSON(out, n)
		}
		if v := terminalReport(out); v != nil {
			v.heading("Node " + id)
			labels := strings.Join(n.Hardware.Labels, ", ")
			if labels == "" {
				labels = "none"
			}
			v.fields([2]string{"Sharing", onOff(n.Hardware.Concurrent)}, [2]string{"Backfill", onOff(n.Hardware.Backfill)}, [2]string{"Auto-transfer", onOff(!n.DeclineAuto)}, [2]string{"Labels", labels})
			return nil
		}
		fmt.Fprintf(out, "%s  Sharing %s  Backfill %s  Auto-transfer %s  Labels [%s]\n", clean(id), onOff(n.Hardware.Concurrent), onOff(n.Hardware.Backfill), onOff(!n.DeclineAuto), safeText(strings.Join(n.Hardware.Labels, ", ")))
		return nil
	}
	e := &control.NodeEdit{ID: id}
	switch args[2] {
	case "labels":
		e.Labels = parseNodeLabels(args[3])
	case "sharing", "backfill", "auto-transfer":
		enabled := args[3] == "on" || args[3] == "true"
		if !enabled && args[3] != "off" && args[3] != "false" {
			return errors.New("choose on or off")
		}
		switch args[2] {
		case "sharing":
			e.Concurrent = &enabled
		case "backfill":
			e.Backfill = &enabled
		case "auto-transfer":
			e.AcceptAutoTransfer = &enabled
		}
	default:
		return errors.New("choose sharing, backfill, auto-transfer or labels")
	}
	a := control.Action{Kind: "node-policy", RequestID: o.request, Node: e}
	var saved control.NodePolicy
	if err := c.Call(ctx, o.node, "/v1/actions", a, &saved); err != nil {
		return err
	}
	if o.json {
		return printJSON(out, saved)
	}
	fmt.Fprintln(out, "Saved settings for", clean(id))
	return nil
}
