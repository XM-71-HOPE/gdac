package daemon

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/executor"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
	"gdac/internal/runtime"
	"golang.org/x/sys/unix"
)

type server struct {
	nextChange time.Time
	boot       string
	catalog    control.Catalog
	checks     map[string]chan error
	finished   *copyResult
	storage    *packages.Store
	copying    string
	copies     chan copyResult
	dir        string
	cfg        config.Node
	db         *cluster.Store
	session    *cluster.Session
	executor   executor.Executor
	preparing  map[string]control.Preparation
	completed  chan prepared
	facts      control.Facts
}

func Serve(ctx context.Context, root string) error {
	dir, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	var cfg config.Node
	if err := local.Read(filepath.Join(dir, "config.json"), &cfg); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("a daemon already owns this node directory")
	}
	if err := local.MarkDaemon(lock); err != nil {
		return err
	}
	tlsConfig, err := identity.In(filepath.Join(dir, "api")).TLS()
	if err != nil {
		return err
	}
	if tlsConfig.Certificates[0].Leaf.Subject.CommonName != "node-"+cfg.ID {
		return errors.New("node API identity mismatch")
	}
	seeds := filepath.Join(dir, "voters.json")
	if cfg.EntryOnly {
		var voters []cluster.Member
		if err := local.Read(seeds, &voters); err == nil && len(voters) > 0 {
			cfg.Members = voters
		}
	}
	db, err := cluster.Open(cfg.Cluster(dir))
	if err != nil {
		return err
	}
	defer db.Close()
	if db.Voter() == cfg.EntryOnly {
		return errors.New("node role disagrees with voter list")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if stopped := db.Stopped(); stopped != nil {
		go func() {
			select {
			case <-ctx.Done():
			case <-stopped:
				cancel()
			}
		}()
	}
	if err := db.WaitForPromotion(ctx); err != nil {
		return err
	}
	if err := db.InitNetwork(ctx, cfg.Network()); err != nil {
		return err
	}
	boot := config.ID()
	ex := executor.Executor{Backend: runtime.Backend{Root: filepath.Join(dir, "work"), Node: cfg.ID}}
	for ctx.Err() == nil {
		instanceCtx, stop := context.WithCancel(ctx)
		s := &server{boot: boot, cfg: cfg, dir: dir, db: db, executor: ex, preparing: map[string]control.Preparation{}, completed: make(chan prepared, 64)}
		s.executor.Session = config.ID()
		s.storage = &packages.Store{Root: filepath.Join(dir, "packages")}
		s.copies = make(chan copyResult, 1)
		s.checks = map[string]chan error{}
		s.executor.Inputs = s.paths
		s.executor.Verify = s.verify
		s.facts = control.Facts{Session: s.executor.Session, Hardware: cfg.Hardware, Prepared: map[string]control.Preparation{}}
		s.facts.Hardware.ID = cfg.ID
		s.facts.DeclineAuto = cfg.AcceptAutoTransfer != nil && !*cfg.AcceptAutoTransfer
		s.facts.Hardware.Unavailable = "waiting for resource sample"
		info, _ := json.Marshal(s.facts)
		s.session, err = db.Register(instanceCtx, 6, info)
		if err != nil {
			stop()
			if ctx.Err() != nil {
				return nil
			}
			log.Printf("registration: %s", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
			continue
		}
		err = s.loop(instanceCtx, tlsConfig)
		stop()
		if ctx.Err() != nil || err != nil {
			if releaseErr := s.session.Close(); releaseErr != nil {
				log.Printf("registration will expire by lease: %v", releaseErr)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *server) loop(ctx context.Context, cert *tls.Config) error {
	listener, err := net.Listen("tcp", s.cfg.Address(0))
	if err != nil {
		return err
	}
	api := &http.Server{Handler: s.routes(), TLSConfig: cert, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	defer api.Close()
	failed := make(chan error, 1)
	go func() { failed <- api.Serve(tls.NewListener(listener, cert)) }()
	log.Printf("node %s listening on %s (voter=%t)", s.cfg.ID, listener.Addr(), s.db.Voter())
	ticker := time.NewTicker(180 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.session.Done():
			return nil
		case err := <-failed:
			return err
		case <-ticker.C:
			if err := s.tick(ctx); err != nil && !errors.Is(err, cluster.ErrConflict) && ctx.Err() == nil {
				if errors.Is(err, cluster.ErrRetired) {
					return err
				}
				log.Printf("node %s: %v", s.cfg.ID, err)
			}
		}
	}
}

func fleet(v cluster.View, st *control.State) (control.Fleet, error) {
	f := control.Fleet{}
	for id, p := range v.Active {
		var n control.Facts
		if err := json.Unmarshal(p.Data, &n); err != nil {
			return nil, err
		}
		if n.Hardware.ID != id || n.Session == "" {
			return nil, fmt.Errorf("invalid registration for %s", id)
		}
		if age := time.Now().UnixMilli() - n.SampledAt; age > 6000 || age < -6000 {
			n.Hardware.Unavailable = "stale resource sample"
		}
		// Join local samples with the durable overrides from the same read.
		// Only registered compute nodes expose an editable policy.
		n.Policy = nil
		if member := v.Network.Nodes[id]; member.Phase == cluster.Active && member.Compute != nil {
			st.NodePolicies[id].ApplyTo(&n)
		}
		f[id] = n
	}
	return f, nil
}

func (s *server) tick(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	v, err := s.db.Read(ctx)
	if err != nil {
		return err
	}
	if s.cfg.EntryOnly && v.Network.Changing() == "" {
		voters := v.Network.Voters()
		if len(voters) > 0 && !slices.Equal(voters, s.cfg.Members) {
			s.db.Follow(v.Network)
			if err := local.Write(filepath.Join(s.dir, "voters.json"), voters); err != nil {
				return err
			}
			s.cfg.Members = voters
		}
	}
	self := v.Network.Nodes[s.cfg.ID]
	if self.Phase == cluster.Removed {
		return cluster.ErrRetired
	}
	if self.Phase == cluster.Removing {
		return nil
	}
	if self.Phase != cluster.Active {
		return cluster.ErrNoSession
	}
	if _, ok := v.Network.Tickets[s.cfg.ID]; ok {
		delete(v.Network.Tickets, s.cfg.ID)
		return s.session.UpdateNetwork(ctx, v)
	}
	if v.Leader == "" && s.db.Voter() {
		_, err := s.session.Campaign(ctx)
		return err
	}
	if changing := v.Network.Changing(); changing != "" && s.db.Voter() && changing != s.cfg.ID && (v.Leader == s.cfg.ID || v.Leader == changing) && time.Now().After(s.nextChange) {
		s.nextChange = time.Now().Add(time.Second)
		if err := s.session.Advance(ctx, v); err != nil {
			return err
		}
	}
	st, err := control.Decode(v.State)
	if err != nil {
		return err
	}
	f, err := fleet(v, st)
	if err != nil {
		return err
	}
	if f[s.cfg.ID].Session != s.executor.Session {
		return cluster.ErrNoSession
	}
	before := map[string]string{}
	for id, j := range st.Jobs {
		if a := j.Latest(); a != nil && !a.Released {
			before[id] = a.ID
		}
	}
	s.recoverCleanup(st)
	s.copyTick(parent, st)
	if s.db.Voter() {
		s.updateFacts(parent, st, f)
		info, err := json.Marshal(s.facts)
		if err != nil {
			return err
		}
		if !bytes.Equal(info, v.Active[s.cfg.ID].Data) {
			if err := s.session.Publish(ctx, info); err != nil {
				return err
			}
			return nil
		}
		if err := s.executor.Step(st); err != nil {
			return err
		}
	}
	if v.Leader == s.cfg.ID {
		if err := st.Reconcile(f); err != nil {
			return err
		}
	}
	for id, j := range st.Jobs {
		if a := j.Latest(); a != nil && (a.Released && before[id] == a.ID || !a.Released && before[id] != a.ID) {
			st.Catalog.TouchInputs(a, time.Now().Unix())
		}
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if bytes.Equal(data, v.State) {
		return nil
	}
	if v.Leader == s.cfg.ID {
		return s.session.Commit(ctx, v, data)
	}
	return s.session.Record(ctx, v, data)
}
