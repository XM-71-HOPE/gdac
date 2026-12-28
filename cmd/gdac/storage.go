package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/control"
)

func storage(ctx context.Context, c *api.Client, node string, args []string, out io.Writer, asJSON bool) error {
	a := api.StorageAction{Kind: args[0]}
	args = args[1:]
	switch a.Kind {
	case "gc":
		if len(args) > 1 || len(args) == 1 && args[0] != "--apply" && args[0] != "--dry-run" {
			return errors.New("usage: gdac [--node NODE] gc [--apply]")
		}
		a.Apply = len(args) == 1 && args[0] == "--apply"
	case "link", "import":
		if len(args) != 2 {
			return fmt.Errorf("usage: gdac %s /node/path NAME@VERSION", a.Kind)
		}
		a.Path, a.Ref = args[0], args[1]
	case "transfer":
		if len(args) != 3 || args[1] != "--to" {
			return errors.New("usage: gdac transfer NAME@VERSION --to NODE")
		}
		a.Ref, a.Target = args[0], args[2]
	case "verify", "unlink":
		if len(args) != 1 {
			return errors.New("expected NAME@VERSION")
		}
		a.Ref = args[0]
	case "pin", "allow-auto":
		if len(args) != 2 {
			return errors.New("expected NAME@VERSION true|false")
		}
		enabled, err := strconv.ParseBool(args[1])
		if err != nil {
			return err
		}
		a.Ref, a.Enabled = args[0], enabled
	case "storage", "prune":
		var mode string
		target := oneOption(&a.Target)
		for i := 0; i < len(args); i++ {
			switch args[i] {
			case "--auto":
				a.Auto = true
			case "--dry-run", "--apply":
				if mode != "" && mode != args[i] {
					return errors.New("choose either --dry-run or --apply")
				}
				mode = args[i]
				a.Apply = mode == "--apply"
			case "--node", "--unused-for":
				i++
				if i == len(args) {
					return errors.New("missing option value")
				}
				if args[i-1] == "--node" {
					if err := target(args[i]); err != nil {
						return fmt.Errorf("--node: %w", err)
					}
					continue
				}
				input := args[i]
				if d, ok := strings.CutSuffix(input, "d"); ok {
					n, err := strconv.ParseUint(d, 10, 16)
					if err != nil {
						return errors.New("invalid duration")
					}
					input = strconv.Itoa(int(n)*24) + "h"
				}
				d, err := time.ParseDuration(input)
				if err != nil || d < 0 {
					return errors.New("invalid duration")
				}
				a.UnusedSeconds = int64(math.Ceil(d.Seconds()))
			default:
				if strings.HasPrefix(args[i], "-") || a.Ref != "" {
					return fmt.Errorf("unexpected argument %q", args[i])
				}
				a.Ref = args[i]
			}
		}
		if a.Apply && !a.Auto && a.Ref == "" {
			return errors.New("select --auto or one package before applying cleanup")
		}
	}
	if a.Kind == "storage" {
		if a.Apply {
			return errors.New("--apply is for prune and gc")
		}
	} else if a.Kind == "prune" {
		// Cleanup acts on the serving node, never on a remote catalog row.
		if a.Target != "" {
			if node != "" && node != a.Target {
				return errors.New("prune target must match the API endpoint")
			}
			node = a.Target
		}
		a.Target = node
	}
	v := terminalReport(out)
	if a.Kind == "verify" {
		// A successful request records the result even for a bad replica.
		// Keep that JSON on stdout so scripts can inspect the failure.
		var replica control.Replica
		if err := c.Call(ctx, node, "/v1/storage", a, &replica); err != nil {
			return err
		}
		if v == nil || asJSON {
			if err := printJSON(out, replica); err != nil {
				return err
			}
		}
		if replica.Invalid != "" {
			return fmt.Errorf("Verification failed for %s · %s", clean(a.Ref), clean(replica.Invalid))
		}
		if v != nil && !asJSON {
			v.line(0, "32", "Verified "+a.Ref)
		}
		return nil
	}
	var result any
	if v != nil && !asJSON {
		switch a.Kind {
		case "storage":
			result = new(control.Catalog)
		case "gc", "prune":
			result = new([]api.Cleanup)
		case "transfer":
			result = new(control.Transfer)
		case "import", "link", "unlink":
			result = new(control.Version)
		case "pin":
			result = new(control.Replica)
		case "allow-auto":
			result = new(bool)
		}
		if err := c.Call(ctx, node, "/v1/storage", a, result); err != nil {
			return err
		}
		v.storageResult(a, result)
		return nil
	}
	if err := c.Call(ctx, node, "/v1/storage", a, &result); err != nil {
		return err
	}
	return printJSON(out, result)
}
