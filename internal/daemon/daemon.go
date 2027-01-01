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
	"sync"
	"time"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/executor"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
	"gdac/internal/runcheck"
	"gdac/internal/scheduler"
	"golang.org/x/sys/unix"
)

type server struct {
	runtimes    *runcheck.Monitor
	probes      *runcheck.Snapshot
	scratch     scratchQueue
	publishing  *publicationScan
	gcMu        sync.Mutex
	nextGC      time.Time
	entry       *api.Client
	worker      *api.Client
	pending     workerPoll
	storageID   string
	storageDone chan control.StorageReport
	nextChange  time.Time
	boot        string
	catalog     control.Catalog
	checks      map[string]chan error
	finished    *copyResult
	storage     *packages.Store
	copying     string
	cancelCopy  context.CancelFunc
	copies      chan copyResult
	dir         string
	cfg         config.Node
	db          *cluster.Store
	session     *cluster.Session
	executor    executor.Executor
	preparing   map[string]control.Preparation
	completed   chan prepared
	facts       control.Facts
}

func Serve(ctx context.Context, root string) error {
	dir, err := filepath.Abs(root)
	if err != nil {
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
	var cfg config.Node
	if err := local.Read(filepath.Join(dir, "config.json"), &cfg); err != nil {
		return err
	}
	if cfg.Version != config.Version {
		return errors.New("incompatible node credentials: re-enroll in a fresh network with device access control")
	}
	if !cfg.Kind().Votes() {
		if _, err := os.Lstat(filepath.Join(dir, "control")); !os.IsNotExist(err) || cfg.Token != "" || cfg.Directory != nil || len(cfg.Members) > 0 {
			return errors.New("refusing control credentials on a non-voting node")
		}
	}
	tlsConfig, err := identity.In(filepath.Join(dir, "api")).TLS()
	if err != nil {
		return err
	}
	if tlsConfig.Certificates[0].Leaf.Subject.CommonName != "node-"+cfg.ID {
		return errors.New("node API identity mismatch")
	}
	var runtimes *runcheck.Monitor
	if cfg.Kind().Executes() {
		backend := runcheck.Backend(dir, cfg)
		runtimes = runcheck.New(backend)
		runtimes.Refresh(ctx, "--all")
		stop, err := runtimes.Listen(ctx, dir)
		if err != nil {
			return fmt.Errorf("local runtime checks: %w", err)
		}
		defer stop()
		if err := backend.RecoverBases(); err != nil {
			return fmt.Errorf("recover shared environment cache: %w", err)
		}
	}
	if !cfg.Kind().Votes() {
		c, err := api.WorkerClient(dir, cfg)
		if err != nil {
			return err
		}
		s := newServer(dir, cfg, config.ID())
		s.runtimes = runtimes
		s.facts.Runtimes = runtimes.Snapshot()
		if cfg.Kind() == cluster.Entry {
			s.entry = c
		} else if cfg.Kind() == cluster.Worker {
			s.worker = c
		} else {
			return errors.New("unknown node role")
		}
		return s.loop(ctx, tlsConfig)
	}
	db, err := cluster.Open(cfg.Cluster(dir))
	if err != nil {
		return err
	}
	defer db.Close()
	if db.Voter() != cfg.Kind().Votes() {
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
	for ctx.Err() == nil {
		instanceCtx, stop := context.WithCancel(ctx)
		s := newServer(dir, cfg, boot)
		s.runtimes = runtimes
		s.facts.Runtimes = runtimes.Snapshot()
		s.db = db
		info, _ := json.Marshal(s.facts)
		s.session, err = db.Register(instanceCtx, 6, info)
		if err != nil {
			stop()
			if ctx.Err() != nil || errors.Is(err, cluster.ErrRetired) {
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
	binding := s.cfg.Machine
	ip, err := cluster.ListenIP(binding.Host)
	if err != nil {
		return err
	}
	binding.Host = ip
	listener, err := net.Listen("tcp", binding.Address(0))
	if err != nil {
		return err
	}
	api := &http.Server{Handler: s.routes(), TLSConfig: cert, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	defer api.Close()
	if s.cfg.Kind().Executes() {
		stopScratch := s.scratch.start(ctx, s.executor.Backend)
		defer stopScratch()
	}
	failed := make(chan error, 1)
	go func() { failed <- api.Serve(tls.NewListener(listener, cert)) }()
	log.Printf("node %s listening on %s (voter=%t)", s.cfg.ID, listener.Addr(), s.cfg.Kind().Votes())
	var done <-chan struct{}
	if s.session != nil {
		done = s.session.Done()
	}
	const activeRate = 180 * time.Millisecond
	rate := activeRate
	if s.entry != nil {
		rate = time.Second
	}
	ticker := time.NewTicker(rate)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-done:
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
			// Keep idle relay traffic low without adding a second of latency
			// to each step of an active storage request.
			if s.entry != nil {
				next := time.Second
				if s.copying != "" || s.storageDone != nil || s.pending.Storage != nil {
					next = activeRate
				}
				if next != rate {
					rate = next
					ticker.Reset(rate)
				}
			}
		}
	}
}

func fleet(v cluster.View, st *control.State) (control.Fleet, error) {
	f := control.Fleet{}
	now := time.Now().UnixMilli()
	for id, p := range v.Active {
		var n control.Facts
		if err := json.Unmarshal(p.Data, &n); err != nil {
			return nil, err
		}
		if n.Hardware.ID != id || n.Session == "" {
			return nil, fmt.Errorf("invalid registration for %s", id)
		}
		member := v.Network.Nodes[id]
		n.Policy = nil
		n.Ephemeral = !member.Kind().Votes()
		// A restored lease alone does not prove a portable Entry is back.
		n.TransferUnavailable = member.Kind() == cluster.Entry && (!n.StorageOps || !v.Confirmed(id, now))
		if member.Phase == cluster.Active && !member.Kind().Executes() {
			n.Hardware = scheduler.Node{ID: id, Unavailable: "no compute role"}
			n.Prepared = nil
			n.Runtimes = nil
		} else if age := now - n.SampledAt; age > 6000 || age < -6000 {
			n.Hardware.Unavailable = "stale resource sample"
		}
		// Join local samples with the durable overrides from the same read.
		// Compute settings follow execution eligibility, independent of voting.
		if member.Phase == cluster.Active && member.Kind().Executes() {
			st.NodePolicies[id].ApplyTo(&n)
		}
		f[id] = n
	}
	return f, nil
}

func (s *server) tick(parent context.Context) error {
	s.refreshRuntimes()
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	if s.entry != nil {
		return s.entryTick(parent, ctx)
	}
	if s.worker != nil {
		return s.workerTick(parent, ctx)
	}
	v, err := s.db.Read(ctx)
	if err != nil {
		return err
	}
	self := v.Network.Nodes[s.cfg.ID]
	if self.Phase == cluster.Active && self.Kind() != s.cfg.Kind() {
		return errors.New("node role disagrees with directory")
	}
	if self.Phase == cluster.Removed {
		return cluster.ErrRetired
	}
	if self.Phase == cluster.Removing {
		return nil
	}
	if self.Phase != cluster.Active {
		return cluster.ErrNoSession
	}
	if err := s.session.Heartbeat(ctx, v); err != nil {
		return err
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
	// Use the majority read *before* Step changes any release evidence.
	if ids := s.scratch.request(); len(ids) > 0 {
		s.scratch.confirm(releasedScratch(st, s.cfg.ID, ids))
	}
	before := map[string]string{}
	for id, j := range st.Jobs {
		if a := j.Latest(); a != nil && !a.Released {
			before[id] = a.ID
		}
	}
	s.recoverCleanup(st)
	s.copyTick(parent, st)
	var publication *control.PublicationResult
	if s.cfg.Kind().Executes() {
		publication = s.publicationTick(parent, st.NextPublication(s.cfg.ID))
		s.updateFacts(parent, st, f, st.PreparationOrder(s.cfg.ID, f), nil)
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
	// Only committed publications can feed a preparation or a transfer.
	if publication != nil {
		st.ObservePublication(s.cfg.ID, *publication)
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

func newServer(dir string, cfg config.Node, boot string) *server {
	ex := executor.Executor{Backend: runcheck.Backend(dir, cfg)}
	s := &server{boot: boot, cfg: cfg, dir: dir, executor: ex, preparing: map[string]control.Preparation{}, completed: make(chan prepared, 64)}
	s.executor.Session = config.ID()
	s.storage = &packages.Store{Root: filepath.Join(dir, "packages"), Admit: s.admitStorage, PrepareObject: ex.Backend.PrepareObject}
	s.copies = make(chan copyResult, 1)
	s.checks = map[string]chan error{}
	s.executor.Inputs = s.paths
	s.executor.Verify = s.verify
	s.facts = control.Facts{Session: s.executor.Session, Hardware: cfg.Hardware, Prepared: map[string]control.Preparation{}}
	s.facts.Hardware.ID = cfg.ID
	s.facts.DeclineAuto = cfg.AcceptAutoTransfer != nil && !*cfg.AcceptAutoTransfer
	s.facts.Hardware.Unavailable = "waiting for resource sample"

	if !cfg.Kind().Executes() {
		s.facts.Hardware = scheduler.Node{ID: cfg.ID, Unavailable: "no compute role"}
	}
	return s
}
