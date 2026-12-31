package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"gdac/internal/buildinfo"
	"gdac/internal/config"
	"gdac/internal/daemon"
	"gdac/internal/runtime"
)

const help = `Usage: gdacd [--dir NODE_DIR]
       gdacd [--json] --version
       gdacd --help | -h

Run one GDAC node in the foreground. Press Ctrl+C to stop the daemon.
Use gdac start and gdac stop to manage a background daemon.

  --dir NODE_DIR  Use this node directory instead of GDAC_NODE_DIR.
                  If neither is set, read the node ID from ROOT/local.json
                  and use ROOT/nodes/ID. ROOT is GDAC_ROOT or ~/.gdac.
  --version       Print the local daemon version and revision, then exit.
  --json          Format version information as JSON.
  --help, -h      Show this help and exit.
`

func main() {
	runtime.HandleHelper()
	os.Exit(execute(os.Args[1:], os.Stdout, os.Stderr))
}

func execute(args []string, out, stderr io.Writer) int {
	// Only a foreground invocation may resolve or open a node directory.
	var err error
	switch {
	case len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "-help"):
		_, err = io.WriteString(out, help)
	case slices.Equal(args, []string{"--version"}):
		err = buildinfo.Write(out, "gdacd", false)
	case slices.Equal(args, []string{"--json", "--version"}), slices.Equal(args, []string{"--version", "--json"}):
		err = buildinfo.Write(out, "gdacd", true)
	default:
		dir, dirErr := nodeDir(args)
		if dirErr != nil {
			fmt.Fprintln(stderr, "gdacd:", dirErr)
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		err = daemon.Serve(ctx, dir)
	}
	if err != nil {
		fmt.Fprintln(stderr, "gdacd:", err)
		return 1
	}
	return 0
}

func nodeDir(args []string) (string, error) {
	// Keep the original Go flag spellings, including -dir and --dir=PATH.
	var key, dir string
	switch len(args) {
	case 0:
		return config.NodeDir()
	case 1:
		key, dir, _ = strings.Cut(args[0], "=")
	case 2:
		if !strings.HasPrefix(args[1], "-") {
			key, dir = args[0], args[1]
		}
	}
	if (key == "--dir" || key == "-dir") && dir != "" {
		return dir, nil
	}
	return "", errors.New("usage: gdacd [--dir NODE_DIR] or gdacd [--json] --version. See gdacd --help")
}
