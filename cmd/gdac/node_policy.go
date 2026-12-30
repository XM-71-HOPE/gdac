package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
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
	if len(args) != 4 {
		return errors.New("usage: gdac node SETTING NODE VALUE")
	}
	id := args[1]
	e := &control.NodeEdit{ID: id}
	switch args[2] {
	case "labels":
		e.Labels = parseNodeLabels(args[3])
	case "max-cpu-only-jobs", "max-parallel-preparations", "preparation-lookahead":
		n, err := strconv.Atoi(args[3])
		if err != nil {
			return errors.New("expected an integer")
		}
		switch args[2] {
		case "max-cpu-only-jobs":
			e.MaxCPUOnlyJobs = &n
		case "max-parallel-preparations":
			e.MaxParallelPreparations = &n
		case "preparation-lookahead":
			e.PreparationLookahead = &n
		}
	case "storage-limit":
		var size domain.Bytes
		if args[3] != "unlimited" && (size.UnmarshalText([]byte(args[3])) != nil || size <= 0) {
			return errors.New("expected unlimited or a positive storage size such as 200GiB")
		}
		e.StorageLimit = new(int64(size))
	case "instance-retention":
		e.InstanceRetention = args[3]
	case "sharing", "backfill", "auto-transfer", "auto-gc":
		enabled := args[3] == "on" || args[3] == "true"
		if !enabled && args[3] != "off" && args[3] != "false" {
			return errors.New("choose on or off")
		}
		switch args[2] {
		case "sharing":
			e.Concurrent = &enabled
		case "backfill":
			e.Backfill = &enabled
		case "auto-gc":
			e.AutoGC = &enabled
		case "auto-transfer":
			e.AcceptAutoTransfer = &enabled
		}
	default:
		return errors.New("unknown node setting, see gdac help node")
	}
	a := control.Action{Kind: "node-policy", RequestID: o.request, Node: e}
	var saved control.NodePolicy
	if err := c.Call(ctx, o.via, "/v1/actions", a, &saved); err != nil {
		return &requestError{err, a.RequestID}
	}
	if o.json {
		return printJSON(out, saved)
	}
	if v := terminalReport(out); v != nil {
		setting := [2]string{args[2], clean(args[3])}
		switch {
		case e.StorageLimit != nil && saved.StorageLimit != nil:
			setting = [2]string{"Storage limit", displayLimit(saved.StorageLimit)}
		case e.Concurrent != nil && saved.Concurrent != nil:
			setting = [2]string{"Sharing", onOff(*saved.Concurrent)}
		case e.Backfill != nil && saved.Backfill != nil:
			setting = [2]string{"Backfill", onOff(*saved.Backfill)}
		case e.AcceptAutoTransfer != nil && saved.AcceptAutoTransfer != nil:
			setting = [2]string{"Auto-transfer", onOff(*saved.AcceptAutoTransfer)}
		case e.Labels != nil && saved.Labels != nil:
			labels := strings.Join(*saved.Labels, ", ")
			if labels == "" {
				labels = "none"
			}
			setting = [2]string{"Labels", labels}
		}
		v.receipt("Saved settings for "+id, setting)
		return nil
	}
	fmt.Fprintln(out, "Saved settings for", clean(id))
	return nil
}
