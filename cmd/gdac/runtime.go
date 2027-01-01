package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/runtime"
)

func (o commonOptions) setupNative(ctx context.Context, args []string, out io.Writer) error {
	if o.fromTUI || o.explicitDir || o.via != "" {
		return errors.New("run gdac runtime setup native locally outside the TUI, with --dir NODE_DIR after native")
	}
	if len(args) < 1 || args[0] != "native" {
		return errors.New("usage: gdac runtime setup native [--dir NODE_DIR] [--allow-unix --uid-range FIRST-LAST --read-gid GID] [--allow-unix-gpu GPU-UUID]")
	}
	var dir string
	var options runtime.NativeOptions
	f := flag.NewFlagSet("runtime setup native", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Func("allow-unix-gpu", "dedicated NVIDIA GPU UUID", oneOption(&options.GPU))
	f.Func("dir", "local node directory", oneOption(&dir))
	f.Func("uid-range", "exclusive range of numeric UID/GID pairs", oneOption(&options.UIDRange))
	f.Func("read-gid", "reserved supplementary group", oneOption(&options.ReadGID))
	f.BoolVar(&options.AllowUnix, "allow-unix", false, "authorize the Unix fallback on this node")
	f.BoolVar(&o.json, "json", o.json, "structured output")
	if err := f.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return showHelp(out, []string{"runtime", "setup"})
	} else if err != nil {
		return err
	}
	if len(f.Args()) != 0 {
		return errors.New("unexpected argument to runtime setup native")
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
	var node config.Node
	if err := local.Read(filepath.Join(dir, "config.json"), &node); err != nil {
		return err
	}
	if node.Version != config.Version || !node.Kind().Executes() || !identity.ValidName(node.ID) {
		return errors.New("expected a current local Compute or Worker node directory")
	}
	backend := runtime.Backend{Node: node.ID, Root: filepath.Join(dir, "work")}
	backend.ConfigureNative(node.Kind() == cluster.Worker && !node.Virtual)
	result, err := backend.SetupNative(ctx, options)
	if err != nil {
		return err
	}
	if o.json {
		return printJSON(out, result)
	}
	fmt.Fprintf(out, "Native and venv on %s\n  Backend       %s\n  Unix allowed  %t\n  Changed       %t\n", result.Node, result.Backend, result.UnixAllowed, result.Changed)
	if result.UnixAllowed {
		fmt.Fprintf(out, "  UID/GID pairs %s\n  Read GID      %d\n  Landlock ABI  %d\n", result.UIDRange, result.ReadGID, result.LandlockABI)
		fmt.Fprintf(out, "  Unix IPC      %s\n", result.IPC)
	}
	if result.GPU != "" {
		fmt.Fprintf(out, "  Unix GPU      %s\n", result.GPU)
	}

	for _, message := range result.Diagnostics {
		fmt.Fprintln(out, message)
	}
	return nil
}
