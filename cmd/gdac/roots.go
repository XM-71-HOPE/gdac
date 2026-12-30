package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/identity"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

func (o commonOptions) roots(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected node roots list, add or remove")
	}
	if args[0] == "list" {
		var a api.StorageAction
		a.Kind = "roots"
		if err := storageArgs(&a, args[1:]); err != nil {
			return err
		}
		c, err := api.Open(o.dir)
		if err != nil {
			return err
		}
		if a.Target == "" {
			a.Target = c.DefaultEndpoint()
		}
		if !identity.ValidName(a.Target) {
			return errors.New("select a valid target with --node")
		}
		var members map[string]cluster.Participant
		if err := c.Call(ctx, o.via, "/v1/network", nil, &members); err != nil {
			return err
		}
		via, err := storageEndpoint(o.via, a.Target, members[a.Target])
		if err != nil {
			return err
		}
		result, err := c.PackageRoots(ctx, via, a.Target)
		if err != nil {
			return err
		}
		if o.json {
			return printJSON(out, result)
		}
		v := terminalReport(out)
		if v == nil {
			v = &report{Writer: out}
		}
		v.heading(fmt.Sprintf("Package roots on %s (%d)", a.Target, len(result.Roots)))
		for _, r := range result.Roots {
			v.line(2, "", fmt.Sprintf("%-12s  %s", r.Source, r.Path))
		}
		return nil
	}
	if o.fromTUI || o.explicitVia || o.explicitDir || o.json {
		return errors.New("edit package roots locally outside the TUI, using --dir NODE_DIR after the command")
	}
	if (args[0] != "add" && args[0] != "remove") || len(args) < 2 || !config.RootPath(args[1]) {
		return errors.New("expected gdac node roots add|remove /absolute/path [--force] [--dir NODE_DIR]")
	}
	path := args[1]
	var dir string
	force := false
	for i := 2; i < len(args); i++ {
		switch {
		case args[0] == "remove" && args[i] == "--force" && !force:
			force = true
		case args[i] == "--dir" && dir == "" && i+1 < len(args) && args[i+1] != "":
			i++
			dir = args[i]
		case strings.HasPrefix(args[i], "--dir=") && len(args[i]) > 6 && dir == "":
			dir = args[i][6:]
		default:
			return fmt.Errorf("unexpected local root option %q", args[i])
		}
	}
	var err error
	if dir == "" {
		dir, err = config.NodeDir()
		if err != nil {
			return err
		}
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := config.CheckRootDir(dir); err != nil {
		return err
	}
	// Refuse before asking the voter to change replica status if this
	// user cannot persist a local ACL in the first place.
	if err := unix.Access(dir, unix.W_OK|unix.X_OK); err != nil {
		return fmt.Errorf("cannot edit local node directory: %w", err)
	}
	lock, err := config.LockRoots(dir, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	var n config.Node
	if err := local.Read(filepath.Join(dir, "config.json"), &n); err != nil {
		return err
	}
	if n.Version != config.Version || !identity.ValidName(n.ID) {
		return errors.New("expected a local node directory")
	}
	roots, err := config.ReadRoots(dir, n.LinkRoots)
	if err != nil {
		return err
	}
	if args[0] == "add" {
		if !config.ValidRoot(dir, path) {
			return errors.New("root overlaps GDAC private directories; only the exact node inbox is allowed")
		}
		if err := config.CheckRootDir(path); err != nil {
			if path != filepath.Join(dir, "inbox") || !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if roots.Has(path) {
			return errors.New("package root already exists")
		}
		roots = append(roots, config.PackageRoot{Path: path, Source: "local"})
	} else {
		if !roots.Has(path) {
			return errors.New("package root not found")
		}
		roots = slices.DeleteFunc(roots, func(x config.PackageRoot) bool { return x.Path == path })
		c, err := api.WorkerClient(dir, n)
		if err != nil {
			return fmt.Errorf("cannot confirm impact: %w", err)
		}
		req := api.WithdrawRoot{Node: n.ID, Path: path, Remaining: roots, Force: force}
		var impact api.RootImpact
		if err := c.Call(ctx, "", "/v1/worker/withdraw-root", req, &impact); err != nil {
			return fmt.Errorf("cannot confirm impact; local roots unchanged, check replica status before retrying: %w", err)
		}
		if impact.Affected == nil {
			return errors.New("cannot confirm impact, check daemon version")
		}
		fmt.Fprintf(out, "Affected links on %s (%d)\n", n.ID, len(impact.Affected))
		for _, ref := range impact.Affected {
			fmt.Fprintf(out, "  %s\n", safeText(ref))
		}
		if !impact.Applied {
			return errors.New("removal would revoke access, use --force to keep registrations and files but block future reads")
		}
	}
	if err := local.Write(filepath.Join(dir, config.RootsFile), roots); err != nil {
		return fmt.Errorf("cannot persist roots, check roots and verify links before retrying: %w", err)
	}
	fmt.Fprintf(out, "Updated package roots on %s. Existing open files and mounts are unchanged.\n", n.ID)
	return nil
}
