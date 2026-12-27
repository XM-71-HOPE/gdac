package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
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

func (o commonOptions) invite(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("invite", flag.ContinueOnError)
	f.SetOutput(out)
	root := f.String("dir", "", "deployment root containing client credentials")
	var m config.Machine
	f.StringVar(&m.ID, "id", "", "new node ID")
	f.StringVar(&m.Host, "host", "", "new node IP address")
	f.IntVar(&m.Port, "port", 9870, "first of three ports")
	role := f.String("role", "", "node role: entry (default), worker, voter or compute")
	access := f.String("access", "none", "client access: none, viewer, operator or admin")
	trust := f.Bool("trust-voter", false, "confirm trust in this voting member")
	f.BoolVar(&m.EntryOnly, "entry-only", false, "non-voting API node")
	ttl := f.Duration("ttl", 30*time.Minute, "time to redeem")
	virtual := f.String("virtual", "", "simulated GPU capacity")
	dest := f.String("out", "", "new private invitation file")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *dest == "" || f.NArg() != 0 {
		return errors.New("usage: gdac invite [--dir ROOT] --id NODE --host IP [--role ROLE] --out NEW_FILE")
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
	if *trust && !m.Kind().Votes() {
		return errors.New("--trust-voter requires --role compute or voter")
	}
	if err := virtualGPU(&m, *virtual); err != nil {
		return err
	}
	if err := m.ValidateJoin(); err != nil {
		return err
	}
	if _, err := os.Lstat(*dest); !os.IsNotExist(err) {
		return errors.New("invitation output must be a new file")
	}
	if m.Kind().Votes() {
		fmt.Fprintln(out, "WARNING: A voting member can lead scheduling and access all control data. Trust its system administrator with the entire network.")
		if !*trust {
			if in == nil {
				return errors.New("voting member requires --trust-voter")
			}
			fmt.Fprint(out, "Trust this voting member? [y/N] ")
			answer, _ := bufio.NewReader(io.LimitReader(in, 64)).ReadString('\n')
			switch strings.ToLower(strings.TrimSpace(answer)) {
			case "yes", "y":
				*trust = true
			default:
				return errors.New("invitation cancelled, use --trust-voter to confirm non-interactively")
			}
		}
	}
	clientDir := o.dir
	if *root != "" {
		clientDir = filepath.Join(*root, "client")
	}
	c, err := api.Open(clientDir)
	if err != nil {
		return err
	}
	var ticket config.Invitation
	req := config.InviteRequest{Machine: m, Lifetime: *ttl, TrustVoter: *trust}
	if err = c.Call(ctx, o.node, "/v1/invite", req, &ticket); err != nil {
		return err
	}
	data, err := json.Marshal(ticket)
	if err != nil {
		return err
	}
	if err = identity.WriteNew(*dest, data); err != nil {
		return err
	}
	if v := terminalReport(out); v != nil {
		v.heading("Invitation for " + m.ID)
		v.fields([2]string{"Role", string(m.Kind())}, [2]string{"Access", string(m.Access)}, [2]string{"File", *dest}, [2]string{"Expires", time.Unix(ticket.Expires, 0).UTC().Format(time.RFC3339)})
		v.line(2, "33", "Send only the invitation file to the new host.")
		return nil
	}
	fmt.Fprintf(out, "Private invitation for %s (%s, %s) expires at %s. Send only %s to the new host.\n", m.ID, m.Kind(), m.Access, time.Unix(ticket.Expires, 0).UTC().Format(time.RFC3339), clean(*dest))
	return nil
}

func initJoin(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	return local.Write(filepath.Join(dir, "join.json"), config.Claim{Proof: config.ID()})
}

func join(args []string, out io.Writer) error {
	f := flag.NewFlagSet("join", flag.ContinueOnError)
	f.SetOutput(out)
	root := f.String("dir", config.Root(), "new or join-ready local root")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 || *root == "" {
		return errors.New("usage: gdac join [--dir ROOT] INVITATION")
	}
	var i config.Invitation
	if err := local.Read(f.Arg(0), &i); err != nil {
		return err
	}
	if !identity.ValidName(i.ID) || len(i.Key) != 32 || i.Expires <= time.Now().Unix() || i.Seeds.Endpoints[i.Seeds.Default] == "" {
		return errors.New("invalid or expired invitation")
	}
	if _, err := os.Stat(*root); os.IsNotExist(err) {
		if err := initJoin(*root); err != nil {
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
	claim.ID = i.ID
	if err := local.Write(path, claim); err != nil {
		return err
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
		if err = c.Call(ctx, "", "/v1/join", claim, &w); err != nil {
			return fmt.Errorf("join failed, retry with the same local directory: %w", err)
		}
		if len(w.Sealed) > 0 {
			if err = i.Materialize(*root, w); err != nil {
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
	f.SetOutput(out)
	dir := f.String("dir", "", "local node directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: gdac leave [--dir NODE_DIR]")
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
	fmt.Fprintf(out, "Retirement requested for %s. Check gdac network on an authorized client. Local files are retained.\n", n.ID)
	return nil
}

// Write the next secret before the atomic exchange. If the response is
// lost, the caller still possesses both candidates. Never log either value.
func recoverClient(ctx context.Context, c *api.Client, o commonOptions, args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("recover", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	from := f.String("file", "", "current recovery file")
	to := f.String("out", "", "new recovery file")
	if f.Parse(args) != nil || f.NArg() != 0 || *to == "" || o.fromTUI || o.node != "" {
		return errors.New("usage: gdac recover --out NEW_FILE [--file CODE_FILE] from a terminal")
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
	fmt.Fprintln(out, "Admin access granted. Previous code invalidated. Store the replacement separately.")
	return nil
}
