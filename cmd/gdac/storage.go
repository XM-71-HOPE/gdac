package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/identity"
	"gdac/internal/packages"
	"golang.org/x/term"
)

// A catalog filter is independent of the HTTP peer. Mutations of local
// files run only on their target and never fail over to another machine.
func parseStorage(args []string) (api.StorageAction, error) {
	a := api.StorageAction{Kind: args[0]}
	err := storageArgs(&a, args[1:])
	if err == nil && a.Target != "" && !identity.ValidName(a.Target) {
		err = errors.New("invalid target node")
	}
	if err == nil && a.Ref != "" {
		_, _, err = packages.ParseRef(a.Ref)
	}
	return a, err
}

func storageArgs(a *api.StorageAction, args []string) error {
	var operands []string
	target := oneOption(&a.Target)
	expected := oneOption(&a.ExpectedDigest)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--expected-digest" || strings.HasPrefix(arg, "--expected-digest=") {
			if a.Kind != "import" && a.Kind != "link" {
				return errors.New("--expected-digest is only for package link and import")
			}
			val, inline := strings.CutPrefix(arg, "--expected-digest=")
			if !inline {
				i++
				if i == len(args) {
					return errors.New("missing --expected-digest value")
				}
				val = args[i]
			}
			if expected(val) != nil || !packages.DigestOK(val) {
				return errors.New("expected one full manifest digest (64 lowercase hex digits)")
			}
		} else if arg == "--node" || strings.HasPrefix(arg, "--node=") {
			switch a.Kind {
			case "gc", "transfer", "allow-auto":
				return fmt.Errorf("%s does not take --node", publicName(a.Kind))
			}
			val, inline := strings.CutPrefix(arg, "--node=")
			if !inline {
				i++
				if i == len(args) {
					return errors.New("missing --node value")
				}
				val = args[i]
			}
			if err := target(val); err != nil {
				return fmt.Errorf("--node: %w", err)
			}
		} else {
			operands = append(operands, arg)
		}
	}
	args = operands
	switch a.Kind {
	case "roots":
		if len(args) != 0 {
			return errors.New("usage: gdac node roots list [--node NODE]")
		}
	case "gc":
		if len(args) == 3 && (args[1] == "--pin" || args[1] == "--unpin") && identity.ValidName(args[2]) {
			a.Kind = "instance-" + strings.TrimPrefix(args[1], "--")
			a.Target, a.Path, a.Apply = args[0], args[2], true
			return nil
		}
		if len(args) < 1 || len(args) > 2 || len(args) == 2 && args[1] != "--apply" && args[1] != "--dry-run" {
			return errors.New("usage: gdac node gc NODE [--dry-run | --apply | --pin ID | --unpin ID]")
		}
		a.Target = args[0]
		a.Apply = len(args) == 2 && args[1] == "--apply"
		if !identity.ValidName(a.Target) {
			return errors.New("invalid target node")
		}
	case "link", "import":
		if len(args) != 2 || !strings.HasPrefix(args[0], "/") || args[1] == "" {
			return fmt.Errorf("usage: gdac package %s /node/path NAME@VERSION [--node NODE] [--expected-digest HEX]", a.Kind)
		}
		a.Path, a.Ref = args[0], args[1]
	case "transfer":
		if len(args) != 3 || args[0] == "" || args[1] != "--to" || args[2] == "" {
			return errors.New("usage: gdac package transfer NAME@VERSION --to NODE")
		}
		a.Ref, a.Target = args[0], args[2]
	case "verify", "unlink", "inspect", "rm", "pin", "unpin":
		if len(args) != 1 || args[0] == "" {
			return fmt.Errorf("expected NAME@VERSION. See gdac help package %s", a.Kind)
		}
		a.Ref = args[0]
		switch a.Kind {
		case "inspect":
			a.Kind = "storage"
		case "rm":
			if a.Target == "" {
				return errors.New("usage: gdac package rm NAME@VERSION --node NODE")
			}
			a.Kind = "prune"
			a.Apply = true
		case "pin", "unpin":
			a.Enabled = a.Kind == "pin"
			a.Kind = "pin"
		}
	case "allow-auto":
		if len(args) != 2 || args[0] == "" || args[1] != "true" && args[1] != "false" {
			return errors.New("expected NAME@VERSION true|false")
		}
		a.Ref, a.Enabled = args[0], args[1] == "true"
	case "storage", "prune", "forget":
		var mode string

		for i := 0; i < len(args); i++ {
			switch args[i] {
			case "--broken":
				if a.Kind != "forget" || a.Broken {
					return errors.New("use --broken once with package forget")
				}
				a.Broken = true
			case "--auto":
				if a.Kind == "forget" {
					return errors.New("use --broken or one package")
				}
				a.Auto = true
			case "--dry-run", "--apply":
				if a.Kind != "prune" && a.Kind != "forget" {
					return errors.New("--dry-run and --apply are for package prune, package forget or node gc")
				}
				if mode != "" && mode != args[i] {
					return errors.New("choose either --dry-run or --apply")
				}
				mode = args[i]
				a.Apply = mode == "--apply"
			case "--unused-for":
				if a.Kind == "forget" {
					return errors.New("package forget does not accept --unused-for")
				}
				i++
				if i == len(args) {
					return errors.New("missing option value")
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
				if args[i] == "" || strings.HasPrefix(args[i], "-") || a.Ref != "" {
					return fmt.Errorf("unexpected argument %q", args[i])
				}
				a.Ref = args[i]
			}
		}
		if a.Kind == "forget" {
			if a.Target == "" || a.Broken == (a.Ref != "") {
				return errors.New("usage: gdac package forget (NAME@VERSION | --broken) --node NODE [--dry-run | --apply]")
			}
			a.Apply = mode == "--apply" || !a.Broken && mode == ""
			return nil
		}
		if a.Apply && !a.Auto && a.Ref == "" {
			return errors.New("select --auto or one package before applying cleanup")
		}
	}
	if a.Kind == "prune" && a.Auto && a.Ref != "" {
		return errors.New("choose either --auto or one package")
	}
	return nil
}

func (o commonOptions) storage(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	node, asJSON := o.via, o.json
	a, err := parseStorage(args)
	if err != nil {
		return err
	}
	local := a.Kind != "storage" && a.Kind != "transfer" && a.Kind != "allow-auto"
	c, err := api.Open(o.dir)
	if err != nil {
		return diagnostic.Wrap("client_not_configured", err)
	}
	if local {
		if a.Target == "" {
			a.Target = c.DefaultEndpoint()
		}
		if a.Target == "" {
			return diagnostic.Errorf("target_mismatch", "select a storage target")
		}
		var member cluster.Participant
		if a.Target != c.DefaultEndpoint() && a.Target != node {
			var members map[string]cluster.Participant
			if err := c.Call(ctx, node, "/v1/network", nil, &members); err != nil {
				return err
			}
			member = members[a.Target]
		}
		node, err = storageEndpoint(node, a.Target, member)
		if err != nil {
			return err
		}
	}
	v := terminalReport(out)
	if args[0] == "rm" {
		var rows []api.Cleanup
		if err := c.Call(ctx, node, "/v1/storage", a, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			return diagnostic.Errorf("not_found", "no replica of %s on %s", a.Ref, a.Target)
		}
		if rows[0].Reason != api.RemovedReplica {
			return diagnostic.Errorf("replica_protected", "cannot remove %s on %s: %s", a.Ref, a.Target, rows[0].Reason)
		}
		if v != nil && !asJSON {
			v.storageResult(a, &rows)
			return nil
		}
		return printJSON(out, rows)
	}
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
			return diagnostic.Errorf("replica_invalid", "Verification failed for %s · %s", clean(a.Ref), clean(replica.Invalid))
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
		case "gc", "instance-pin", "instance-unpin", "prune", "forget":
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
			var preview *api.Publication
			input, ok := in.(*os.File)
			if !errors.As(err, &preview) || !ok || !term.IsTerminal(int(input.Fd())) {
				return err
			}
			for line := range strings.SplitSeq(publicationText(preview), "\n") {
				v.line(0, "33", line)
			}
			fmt.Fprint(v, "Publish this version? [y/N] ")
			answer, readErr := bufio.NewReader(input).ReadString('\n')
			if readErr != nil || !strings.EqualFold(strings.TrimSpace(answer), "y") {
				return diagnostic.Errorf("cancelled", "publication cancelled")
			}
			a.ExpectedDigest = preview.Digest
			if err := c.Call(ctx, node, "/v1/storage", a, result); err != nil {
				return err
			}
		}
		v.storageResult(a, result)
		return nil
	}
	if err := c.Call(ctx, node, "/v1/storage", a, &result); err != nil {
		return err
	}
	return printJSON(out, result)
}

func publicationText(p *api.Publication) string {
	return fmt.Sprintf("Node      %s\nPackage   %s\nSize      %d bytes\nDigest    %s", p.Node, p.Ref, p.Size, p.Digest)
}

// Workers and entries receive package operations through a serving voter.
func storageEndpoint(via, target string, member cluster.Participant) (string, error) {
	if !member.Kind().Votes() && member.Phase == cluster.Active {
		if via == target {
			return "", diagnostic.Errorf("unsupported_operation", "select a voter with --via and the storage node with --node")
		}
		return via, nil
	}
	if via != "" && via != target {
		return "", diagnostic.Errorf("target_mismatch", "voting target must match --via")
	}
	return target, nil
}
