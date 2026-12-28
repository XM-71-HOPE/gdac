package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"gdac/internal/config"
	"gdac/internal/identity"
	"gdac/internal/local"
)

func service(args []string, out io.Writer) error {
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	dir := f.String("dir", "", "local node directory")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("usage: gdac %s [--dir NODE_DIR]", args[0])
	}
	if *dir == "" {
		d, err := config.NodeDir()
		if err != nil {
			return err
		}
		*dir = d
	}
	if args[0] == "stop" {
		if err := local.StopDaemon(*dir); err != nil {
			return err
		}
		if v := terminalReport(out); v != nil {
			v.receipt("Stopped gdacd")
			v.hint("existing jobs were not cancelled")
			return nil
		}
		fmt.Fprintln(out, "Stopped gdacd. Existing jobs were not cancelled.")
		return nil
	}
	var n config.Node
	if err := local.Read(filepath.Join(*dir, "config.json"), &n); err != nil {
		return err
	}
	if n.Version != config.Version {
		return errors.New("incompatible node credentials: keep the old network isolated, drain it with the old tools, then re-enroll in a fresh network")
	}
	if pid, err := local.DaemonPID(*dir); err != nil {
		return err
	} else if pid != 0 {
		return fmt.Errorf("gdacd is already running (PID %d)", pid)
	}
	probe, err := identity.In(filepath.Join(*dir, "api")).TLS()
	if err != nil {
		return err
	}
	identity.RequirePeer(probe, "node-"+n.ID)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(*dir, "daemon.log")
	log, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), "gdacd"), "--dir", *dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-done:
			return fmt.Errorf("gdacd exited during startup, see %s", path)
		case <-time.After(100 * time.Millisecond):
		}
		owner, err := local.DaemonPID(*dir)
		if err != nil {
			return err
		}
		if owner == cmd.Process.Pid {
			conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 500 * time.Millisecond}, "tcp", n.Address(0), probe)
			if err == nil {
				conn.Close()
				if v := terminalReport(out); v != nil {
					v.heading(fmt.Sprintf("Started gdacd (PID %d)", owner))
					v.line(2, "", "Log  "+path)
					v.hint(`use "gdac network list" with Viewer access or higher to check membership`)
					return nil
				}
				fmt.Fprintf(out, "Started gdacd (PID %d). Log: %s\n", owner, clean(path))
				return nil
			}
			if time.Now().After(deadline) {
				fmt.Fprintf(out, "Started gdacd (PID %d), waiting for network readiness. Log: %s\n", owner, clean(path))
				return nil
			}
		}
		if time.Now().After(deadline) {
			return errors.New("could not confirm daemon startup, inspect daemon.log")
		}
	}
}
