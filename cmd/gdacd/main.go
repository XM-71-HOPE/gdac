package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"gdac/internal/config"
	"gdac/internal/daemon"
	"gdac/internal/runtime"
)

func main() {
	runtime.HandleHelper()
	dir := flag.String("dir", "", "node directory created by gdac init")
	flag.Parse()
	if *dir == "" {
		var err error
		*dir, err = config.NodeDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, "gdacd:", err)
			os.Exit(2)
		}
	}
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := daemon.Serve(ctx, *dir); err != nil {
		fmt.Fprintln(os.Stderr, "gdacd:", err)
		os.Exit(1)
	}
}
