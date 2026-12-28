package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/scheduler"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func virtualGPU(m *config.Machine, value string) error {
	if value == "" {
		return nil
	}
	var size domain.Bytes
	if err := size.UnmarshalText([]byte(value)); err != nil || size == 0 || !m.Kind().Executes() {
		return errors.New("invalid virtual GPU capacity or node role")
	}
	m.Virtual = true
	m.Hardware = scheduler.Node{RAM: 64 * domain.GiB, Concurrent: true, GPUs: []domain.GPU{{UUID: "virtual-0", Name: "gpu0", Model: "simulated", VRAM: size}}}
	return nil
}

type inviteOptions struct {
	config.InviteRequest
	root, dest string
}

func (opts *inviteOptions) parse(args []string, out io.Writer) error {
	f := flag.NewFlagSet("invite", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&opts.root, "dir", "", "deployment root containing client credentials")
	m := &opts.Machine
	f.StringVar(&m.ID, "id", "", "new node ID")
	f.StringVar(&m.Host, "host", "", "legacy: preassign the joining node host")
	f.IntVar(&m.Port, "port", 9870, "first of three ports")
	role := f.String("role", "", "node role: entry (default), worker, voter or compute")
	access := f.String("access", "none", "client access: none, viewer, operator or admin")
	f.BoolVar(&opts.TrustVoter, "trust-voter", false, "confirm trust in this voting member")
	f.BoolVar(&m.EntryOnly, "entry-only", false, "non-voting relay and package storage node")
	f.DurationVar(&opts.Lifetime, "ttl", 30*time.Minute, "time to redeem")
	virtual := f.String("virtual", "", "simulated GPU capacity")
	f.StringVar(&opts.dest, "out", "", "new private invitation file (default NODE.invite)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: gdac network invite [--dir ROOT] --id NODE [--role ROLE] [--out NEW_FILE]")
	}
	if m.EntryOnly && *role != "" {
		return errors.New("choose either --role or --entry-only")
	}
	m.Role = cluster.Role(*role)
	if *role == "" && !m.EntryOnly {
		m.Role = cluster.Entry
	}
	m.Access = cluster.Access(*access)
	if !m.Access.Valid() {
		return errors.New("access must be none, viewer, operator or admin")
	}
	if opts.TrustVoter && !m.Kind().Votes() {
		return errors.New("--trust-voter requires --role compute or voter")
	}
	if err := virtualGPU(m, *virtual); err != nil {
		return err
	}
	if opts.dest == "" {
		opts.dest = m.ID + ".invite"
	}
	if err := m.ValidateInvitation(); err != nil {
		return err
	}
	if opts.Lifetime < time.Second || opts.Lifetime > 24*time.Hour {
		return errors.New("invitation TTL must be between 1s and 24h")
	}
	return nil
}

func (o commonOptions) invite(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	var opts inviteOptions
	if err := opts.parse(args, out); err != nil {
		return err
	}
	m := opts.Machine
	if m.Kind().Votes() {
		fmt.Fprintln(out, "WARNING: A voting member can lead scheduling and access all control data. Trust its system administrator with the entire network.")
		if !opts.TrustVoter {
			if in == nil {
				return errors.New("voting member requires --trust-voter")
			}
			fmt.Fprint(out, "Trust this voting member? [y/N] ")
			answer, _ := bufio.NewReader(io.LimitReader(in, 64)).ReadString('\n')
			switch strings.ToLower(strings.TrimSpace(answer)) {
			case "yes", "y":
				opts.TrustVoter = true
			default:
				return errors.New("invitation cancelled, use --trust-voter to confirm non-interactively")
			}
		}
	}
	clientDir := o.dir
	if opts.root != "" {
		clientDir = filepath.Join(opts.root, "client")
	}
	c, err := api.Open(clientDir)
	if err != nil {
		return err
	}
	ticket, err := issueToFile(ctx, c, o.via, clientDir, opts.dest, opts.InviteRequest)
	if err != nil {
		return err
	}
	if v := terminalReport(out); v != nil {
		v.heading("Invitation for " + m.ID)
		v.fields([2]string{"Role", string(m.Kind())}, [2]string{"Access", string(m.Access)}, [2]string{"File", opts.dest}, [2]string{"Expires", time.Unix(ticket.Expires, 0).UTC().Format(time.RFC3339)})
		v.line(2, "33", "Send only the invitation file to the new host.")
		return nil
	}
	fmt.Fprintf(out, "Private invitation for %s (%s, %s) expires at %s. Send only %s to the new host.\n", m.ID, m.Kind(), m.Access, time.Unix(ticket.Expires, 0).UTC().Format(time.RFC3339), clean(opts.dest))
	return nil
}

func initJoin(dir, host string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	return local.Write(filepath.Join(dir, "join.json"), config.Claim{Proof: config.ID(), Host: host})
}

func join(args []string, out io.Writer) error {
	f := flag.NewFlagSet("join", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	root := f.String("dir", config.Root(), "new or join-ready local root")
	host := f.String("my-host", "", "hostname or IP address other nodes use to reach this node")
	hint := f.String("try-connect", "", "try this host before the addresses in the invitation")
	if err := f.Parse(args); err != nil {
		return err
	}
	const usage = "usage: gdac network join [--dir ROOT] INVITATION [--my-host HOST] [--try-connect HOST]"
	if f.NArg() == 0 {
		return errors.New(usage)
	}
	// Allow flags on either side of the invitation file.
	file := f.Arg(0)
	if err := f.Parse(f.Args()[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || *root == "" {
		return errors.New(usage)
	}
	if *hint != "" && !cluster.ValidHost(*hint) {
		return errors.New("expected a hostname or IP address for --try-connect")
	}
	if *host != "" && !cluster.ValidHost(*host) {
		return errors.New("expected a hostname or IP address for --my-host")
	}
	var i config.Invitation
	if err := local.Read(file, &i); err != nil {
		return err
	}
	if !identity.ValidName(i.ID) || len(i.Key) != 32 || i.Expires <= time.Now().Unix() || i.Seeds.Endpoints[i.Seeds.Default] == "" {
		return errors.New("invalid or expired invitation")
	}
	if !i.NeedsHost && *host != "" {
		return errors.New("host already specified in invitation, omit --my-host")
	}
	if _, err := os.Stat(*root); os.IsNotExist(err) {
		if i.NeedsHost && *host == "" {
			return errors.New("this invitation requires --my-host HOST")
		}
		if err := initJoin(*root, *host); err != nil {
			return err
		}
	}
	lock, err := os.Open(*root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("another join is in progress")
	}
	path := filepath.Join(*root, "join.json")
	var claim config.Claim
	if _, err := os.Lstat(filepath.Join(*root, "local.json")); !os.IsNotExist(err) || local.Read(path, &claim) != nil || claim.ID != "" && claim.ID != i.ID || len(claim.Proof) != 32 {
		return errors.New("refusing to replace an existing deployment, use a new --dir")
	}
	// A conflict or connection failure may precede the first successful
	// claim. Let the voter decide whether the host has already been bound.
	// Do not replace a saved host until a new one is accepted.
	savedHost := claim.Host
	if *host != "" {
		claim.Host = *host
	}
	if i.NeedsHost && !cluster.ValidHost(claim.Host) {
		return errors.New("this invitation requires --my-host HOST")
	}
	if !i.NeedsHost && claim.Host != "" {
		return errors.New("host already specified in invitation, omit --my-host")
	}
	if claim.ID == "" {
		claim.ID = i.ID
		if err := local.Write(path, claim); err != nil {
			return err
		}
		savedHost = claim.Host
	}
	stage, err := os.MkdirTemp(*root, ".join-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err = i.Auth.Install(stage); err != nil {
		return err
	}
	if err = local.Write(filepath.Join(stage, "config.json"), i.Seeds); err != nil {
		return err
	}
	c, err := api.Open(stage)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for {
		var w config.Welcome
		if err = c.Join(ctx, *hint, claim, &w); err != nil {
			return fmt.Errorf("join failed, retry with the same local directory: %w", err)
		}
		if savedHost != claim.Host {
			if err = local.Write(path, claim); err != nil {
				return err
			}
			savedHost = claim.Host
		}
		if len(w.Sealed) > 0 {
			if err = i.InstallClaim(*root, w, claim.Host); err != nil {
				return err
			}
			if v := terminalReport(out); v != nil {
				v.heading("Enrolled " + i.ID)
				v.startHint(filepath.Join(*root, "nodes", i.ID))
				return nil
			}
			fmt.Fprintf(out, "Enrolled %s. Start gdacd --dir %s to connect.\n", i.ID, clean(filepath.Join(*root, "nodes", i.ID)))
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("membership change pending, retry with the same local directory")
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// Leaving uses only the local node's identity. Administration of another
// host requires an Admin's separate remove request.
func leave(args []string, out io.Writer) error {
	f := flag.NewFlagSet("leave", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	dir := f.String("dir", "", "local node directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: gdac network leave [--dir NODE_DIR]")
	}
	if *dir == "" {
		d, err := config.NodeDir()
		if err != nil {
			return err
		}
		*dir = d
	}
	var n config.Node
	if err := local.Read(filepath.Join(*dir, "config.json"), &n); err != nil {
		return err
	}
	if err := api.Leave(context.Background(), *dir, n); err != nil {
		return err
	}
	if v := terminalReport(out); v != nil {
		v.receipt("Retirement requested for " + n.ID)
		v.hint(`local files are retained, check "gdac network list" on an authorized client`)
		return nil
	}
	fmt.Fprintf(out, "Retirement requested for %s. Check gdac network list on an authorized client. Local files are retained.\n", n.ID)
	return nil
}

// Write the next secret before the atomic exchange. If the response is
// lost, the caller still possesses both candidates. Never log either value.
func recoverClient(ctx context.Context, c *api.Client, o commonOptions, args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("recover", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	from := f.String("file", "", "current recovery file")
	to := f.String("out", "", "new recovery file")
	if f.Parse(args) != nil || f.NArg() != 0 || *to == "" || o.fromTUI || o.via != "" {
		return errors.New("usage: gdac network recover --out NEW_FILE [--file CODE_FILE] from a terminal")
	}
	if *from != "" {
		file, err := os.Open(*from)
		if err != nil {
			return err
		}
		defer file.Close()
		in = file
	}
	if in == nil {
		return errors.New("provide a recovery file or pipe the code on stdin")
	}
	var code string
	if file, ok := in.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(out, "Recovery code: ")
		b, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(out)
		if err != nil {
			return err
		}
		code = string(b)
	} else {
		b, err := io.ReadAll(io.LimitReader(in, 128))
		if err != nil {
			return err
		}
		code = strings.TrimSpace(string(b))
	}
	if _, err := hex.DecodeString(code); err != nil || len(code) != 64 {
		return errors.New("expected a recovery code")
	}
	next, err := config.NewRecovery(*to)
	if err != nil {
		return err
	}
	var nodes map[string]cluster.Participant
	if err = c.Call(ctx, "", "/v1/recover", config.Recovery{Code: code, NextHash: config.Fingerprint([]byte(next))}, &nodes); err != nil {
		return fmt.Errorf("recovery unconfirmed, keep both files until verified: %w", err)
	}
	if v := terminalReport(out); v != nil {
		v.receipt("Admin access granted")
		v.line(2, "33", "Previous code invalidated. Store the replacement separately.")
		return nil
	}
	fmt.Fprintln(out, "Admin access granted. Previous code invalidated. Store the replacement separately.")
	return nil
}

func (o commonOptions) confirmForget(args []string, in io.Reader, out io.Writer) (string, error) {
	var node string
	yes := false
	for _, arg := range args {
		switch {
		case arg == "--yes" && !yes:
			yes = true
		case node == "" && identity.ValidName(arg):
			node = arg
		default:
			return "", errors.New("usage: gdac network forget NODE [--yes]")
		}
	}
	if node == "" {
		return "", errors.New("usage: gdac network forget NODE [--yes]")
	}
	if !yes {
		input, isFile := in.(*os.File)
		if in == nil || o.json || isFile && !term.IsTerminal(int(input.Fd())) {
			return "", errors.New("network forget requires --yes in scripts. Old commands may still run and closed dependencies may start")
		}
		fmt.Fprintf(out, "Forget %s permanently? Unresolved jobs will fail, closed dependencies may start, and replica records will be removed. Old processes may keep running.\nType forget to confirm > ", node)
		answer, err := bufio.NewReader(io.LimitReader(in, 64)).ReadString('\n')
		if err != nil || strings.TrimSpace(answer) != "forget" {
			return "", errors.New("forget cancelled")
		}
	}
	return node, nil
}
