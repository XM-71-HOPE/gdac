package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/scheduler"
	"golang.org/x/sys/unix"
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

func invite(args []string, out io.Writer) error {
	f := flag.NewFlagSet("invite", flag.ContinueOnError)
	f.SetOutput(out)
	root := f.String("dir", config.Root(), "original deployment root with the offline signing keys")
	var m config.Machine
	f.StringVar(&m.ID, "id", "", "new node ID")
	f.StringVar(&m.Host, "host", "", "new node IP address")
	f.IntVar(&m.Port, "port", 9870, "first of three ports")
	role := f.String("role", "", "node role: compute (default), worker, voter or entry")
	f.BoolVar(&m.EntryOnly, "entry-only", false, "non-voting API node")
	ttl := f.Duration("ttl", 30*time.Minute, "time to redeem")
	virtual := f.String("virtual", "", "simulated GPU capacity")
	dest := f.String("out", "", "new private invitation file")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *root == "" || *dest == "" || f.NArg() != 0 {
		return errors.New("usage: gdac invite [--dir ROOT] --id NODE --host IP [--role ROLE] --out NEW_FILE")
	}
	if m.EntryOnly && *role != "" {
		return errors.New("choose either --role or --entry-only")
	}
	m.Role = cluster.Role(*role)
	if err := virtualGPU(&m, *virtual); err != nil {
		return err
	}
	if err := m.ValidateJoin(); err != nil {
		return err
	}
	if _, err := os.Lstat(*dest); !os.IsNotExist(err) {
		return errors.New("invitation output must be a new file")
	}
	c, err := api.Open(filepath.Join(*root, "client"))
	if err != nil {
		return err
	}
	ctx := context.Background()
	var n cluster.Network
	if err = c.Call(ctx, "", "/v1/network", nil, &n.Nodes); err != nil {
		return err
	}
	if _, ok := n.Nodes[m.ID]; ok {
		return errors.New("node ID already reserved")
	}
	if err := m.CheckEndpoints(n.Nodes); err != nil {
		return err
	}
	seeds := config.Client{Endpoints: n.Gateways()}
	for _, member := range n.Voters() {
		if seeds.Endpoints[member.ID] != "" {
			seeds.Default = member.ID
			break
		}
	}
	ticket, admission, err := config.IssueInvitation(*root, m, *ttl, seeds)
	if err != nil {
		return err
	}
	data, err := json.Marshal(ticket)
	if err != nil {
		return err
	}
	if err = identity.WriteNew(*dest, data); err != nil {
		return err
	}
	if err = c.Call(ctx, "", "/v1/invite", admission, &n.Nodes); err != nil {
		return fmt.Errorf("could not confirm invitation registration: %w", err)
	}
	if v := terminalReport(out); v != nil {
		v.heading("Invitation for " + m.ID)
		v.fields([2]string{"Role", string(m.Kind())}, [2]string{"File", *dest}, [2]string{"Expires", time.Unix(ticket.Expires, 0).UTC().Format(time.RFC3339)})
		v.line(2, "33", "Send only the invitation file to the new host.")
		return nil
	}
	fmt.Fprintf(out, "Private invitation for %s expires at %s. Send only %s to the new host.\n", m.ID, time.Unix(ticket.Expires, 0).UTC().Format(time.RFC3339), clean(*dest))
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
// host requires an operator's separate remove request.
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
	fmt.Fprintf(out, "Retirement requested for %s. Check gdac network on the operator host. Local files are retained.\n", n.ID)
	return nil
}
