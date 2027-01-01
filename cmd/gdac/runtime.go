package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/runcheck"
	"gdac/internal/runtime"
	"golang.org/x/sys/unix"
)

var errLocalRuntime = errors.New("run locally outside the TUI, with --dir NODE_DIR after the operation")

func (o commonOptions) localRuntime(ctx context.Context, args []string, out io.Writer) error {
	op := args[0]
	edit := op == "allow-unsandboxed"
	if o.fromTUI || o.explicitDir || o.via != "" {
		return errLocalRuntime
	}
	if len(args) < 2 {
		return fmt.Errorf("missing argument for gdac %s", publicName(op))
	}
	name := args[1]
	if edit {
		if name != "on" && name != "off" {
			return errors.New("expected gdac node allow-unsandboxed on|off [--dir NODE_DIR]")
		}
	} else if !slices.Contains(runcheck.Names(), name) && !(op == "runtime-check" && name == "--all") {
		return errors.New("expected native, venv or docker. Use gdac runtime check --all to check every runtime")
	}
	var dir string
	f := flag.NewFlagSet(op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Func("dir", "local node directory", oneOption(&dir))
	if !edit {
		f.BoolVar(&o.json, "json", o.json, "structured output")
	}
	if err := f.Parse(args[2:]); errors.Is(err, flag.ErrHelp) {
		if edit {
			return showHelp(out, []string{"node", op})
		}
		return showHelp(out, []string{"runtime", op[len("runtime-"):]})
	} else if err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected argument for %s", publicName(op))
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
	if edit {
		if os.Geteuid() != 0 {
			return errors.New("changing unsandboxed execution requires the local root administrator")
		}
		if err := config.CheckRootDir(dir); err != nil {
			return err
		}
		if err := runtime.CheckUnixNodePath(dir); err != nil {
			return err
		}
		lock, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			return errors.New("stop the local daemon before changing unsandboxed execution")
		}
	}
	var n config.Node
	path := filepath.Join(dir, "config.json")
	if err := local.Read(path, &n); err != nil {
		return err
	}
	if n.Version != config.Version || !n.Kind().Executes() || !identity.ValidName(n.ID) {
		return errors.New("expected a current local Compute or Worker node directory")
	}
	if edit {
		if name == "on" {
			fmt.Fprintln(out, "Warning: trusted jobs can access files their Unix identity permits. Protect linked inputs and trust jobs to respect device assignments.")
		}
		value := name == "on"
		if n.AllowUnsandboxed != value {
			n.AllowUnsandboxed = value
			if err := local.Write(path, n); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "Unsandboxed execution on %s: %s\n", n.ID, name)
		return nil
	}
	if op == "runtime-setup" {
		if o.json {
			return printJSON(out, map[string]any{"node": n.ID, "runtime": name, "configured": true, "changed": false})
		}
		fmt.Fprintf(out, "%s is built in and needs no setup. Use gdac runtime check %s to test availability.\n", name, name)
		return nil
	}
	pid, err := local.DaemonPID(dir)
	if err != nil {
		return err
	}
	var r runcheck.Report
	if pid != 0 {
		r, err = runcheck.Request(ctx, dir, name)
		if err != nil {
			return err
		}
		if r.Node != n.ID {
			return errors.New("unexpected node in runtime report")
		}
	} else {
		r = runcheck.New(runcheck.Backend(dir, n)).Refresh(ctx, name)
	}
	if o.json {
		return printJSON(out, r)
	}
	fmt.Fprintf(out, "Runtimes on %s\n", n.ID)
	for _, kind := range runcheck.Names() {
		if v, ok := r.Runtimes[kind]; ok {
			fmt.Fprintf(out, "  %-10s %s\n", kind, runtimeLabel(v))
		}
	}
	return nil
}

func runtimeLabel(value control.RuntimeStatus) string {
	label := value.Status
	if value.Backend != "" {
		label += " (" + value.Backend + ")"
	}
	if value.Reason != "" {
		label += "  " + value.Reason
	}
	return safeText(label)
}
