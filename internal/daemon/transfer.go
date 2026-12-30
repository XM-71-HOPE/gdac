package daemon

import (
	"context"

	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
)

func (s *server) peer(w http.ResponseWriter, r *http.Request) {
	cn := r.TLS.PeerCertificates[0].Subject.CommonName
	target, ok := strings.CutPrefix(cn, "node-")
	deny := func() {
		log.Printf("denied replica request from %q for %q", cn, r.URL.Path)
		http.Error(w, "no matching transfer or verification authorization", 403)
	}
	if !ok {
		deny()
		return
	}
	st, view, err := s.state(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	if _, ok := view.Active[target]; !ok {
		deny()
		return
	}
	kind, id, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/peer/"), "/")
	if !ok {
		deny()
		return
	}
	c := st.Catalog
	if kind == "keep" {
		p := c.Pruning[id]
		verifier := p.Verifier
		if verifier == "" {
			verifier = p.Target
		}
		if p.ID == "" || p.ID != r.URL.Query().Get("lock") || p.Keep != s.cfg.ID || verifier != target || !c.Available(p.Ref, s.cfg.ID) {
			deny()
			return
		}
		v := c.Versions[p.Ref]
		if v.Digest != id || v.Replicas[s.cfg.ID].Reference() {
			deny()
			return
		}
		if err := packages.Verify(s.storage.Path(id), id); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		respond(w, id)
		return
	}
	t := c.Transfers[id]
	if t == nil || t.Source != s.cfg.ID || t.Target != target || t.Done || !c.Available(t.Ref, s.cfg.ID) {
		deny()
		return
	}
	v := c.Versions[t.Ref]
	if v.Digest != t.Digest || !packages.DigestOK(t.Digest) {
		deny()
		return
	}
	path, err := s.replicaPath(v)
	if err != nil {
		deny()
		return
	}
	var m packages.Manifest
	if err := local.Read(s.manifestPath(t.Digest), &m); err != nil {
		http.Error(w, "manifest unavailable", 409)
		return
	}
	if kind == "manifest" {
		respond(w, m)
		return
	}
	index, err := strconv.Atoi(r.URL.Query().Get("entry"))
	if kind != "file" || err != nil || index < 0 || index >= len(m) || m[index].Dir {
		deny()
		return
	}
	digest, _, err := m.Identify()
	if err != nil || digest != t.Digest {
		deny()
		return
	}
	file, err := packages.OpenFile(path, m[index])
	if err != nil {
		http.Error(w, "file unavailable", 409)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Length", strconv.FormatInt(m[index].Size, 10))
	_, _ = io.CopyN(w, file, m[index].Size)
}

func (s *server) peerGet(ctx context.Context, node, action string) (io.ReadCloser, error) {
	_, view, err := s.state(ctx)
	if err != nil {
		return nil, err
	}
	remote := view.Network.Endpoints()[node]
	if remote == "" {
		return nil, errors.New("unknown remote node")
	}
	cert, err := identity.In(filepath.Join(s.dir, "api")).TLS()
	if err != nil {
		return nil, err
	}
	identity.RequirePeer(cert, "node-"+node)
	tr := http.Transport{TLSClientConfig: cert, DisableKeepAlives: true}
	req, err := http.NewRequestWithContext(ctx, "GET", remote+"/v1/peer/"+action, nil)
	if err != nil {
		return nil, err
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("peer %s: %s", node, res.Status)
	}
	return res.Body, nil
}

type copyResult struct {
	id  string
	err error
}

func (s *server) receive(ctx context.Context, t control.Transfer) error {
	if m, err := packages.Scan(s.storage.Path(t.Digest)); err == nil {
		if digest, _, err := m.IdentifyForRegistration(); errors.Is(err, packages.ErrManifestTooLarge) {
			return err
		} else if err == nil && digest == t.Digest {
			return s.saveManifest(m, t.Digest)
		}
	}
	body, err := s.peerGet(ctx, t.Source, "manifest/"+t.ID)
	if err != nil {
		return err
	}
	var m packages.Manifest
	// Bound the wire independently. The newline from json.Encoder does
	// not count towards the canonical manifest limit.
	wire := &io.LimitedReader{R: body, N: packages.MaxManifestBytes + (256 << 10)}
	dec := json.NewDecoder(wire)
	err = dec.Decode(&m)
	if err == nil && dec.Decode(new(any)) != io.EOF {
		err = errors.New("trailing manifest data")
	}
	body.Close()
	if wire.N == 0 {
		return packages.ErrManifestTooLarge
	}
	if err != nil {
		return err
	}
	if _, _, err = m.IdentifyForRegistration(); err != nil {
		return err
	}
	err = s.storage.ReceiveContext(ctx, m, t.Digest, func(i int, _ packages.Entry) (io.ReadCloser, error) {
		return s.peerGet(ctx, t.Source, "file/"+t.ID+"?entry="+strconv.Itoa(i))
	})
	if err != nil {
		return err
	}
	return s.saveManifest(m, t.Digest)
}

// At most one active destination writer. Keep the result until the state
// commit is observable; a lost CAS must not trigger another network copy.
func (s *server) copyTick(ctx context.Context, st *control.State) {
	c := &st.Catalog
	if s.copying != "" {
		t := c.Transfers[s.copying]
		// A source may have been forgotten while the destination was
		// receiving data. Cancel the request, then drain this writer's
		// result before starting another copy on the same channel.
		if (t == nil || t.Done) && s.cancelCopy != nil {
			s.cancelCopy()
			s.cancelCopy = nil
		}
		if s.finished == nil {
			select {
			case r := <-s.copies:
				if r.id != s.copying {
					return
				}
				s.finished = &r
			default:
				return
			}
		}
		if t == nil || t.Done {
			s.copying = ""
			s.finished = nil
			return
		}
		// Non-voters report the outcome and wait for the gateway to register it.
		if s.cfg.Kind().Votes() {
			finishCopy(st, t, s.finished.err)
		}
		return
	}
	for _, id := range slices.Sorted(maps.Keys(c.Transfers)) {
		t := c.Transfers[id]
		if t.Target != s.cfg.ID || t.Done {
			continue
		}
		copyCtx, cancel := context.WithCancel(ctx)
		s.copying, s.cancelCopy = id, cancel
		go func(copy control.Transfer) {
			defer cancel()
			s.copies <- copyResult{copy.ID, s.receive(copyCtx, copy)}
		}(*t)
		return
	}
}

// removeReplica protects the keeper in the replicated ledger first. A lost
// response after deletion leaves that protection intact for reconciliation.
func (s *server) removeReplica(ctx context.Context, target, ref string, before time.Time, auto bool) (string, error) {
	var digest string
	remote := target != s.cfg.ID
	var session string
	lock := control.Protection{Boot: s.boot, ID: config.ID(), Target: target, Ref: ref}
	shared := false
	err := s.record(ctx, func(st *control.State, f control.Fleet) error {
		if remote {
			n := f[target]
			if !n.Ephemeral || !n.StorageOps || n.Session == "" {
				return errors.New("node offline or missing storage support")
			}
			lock.Verifier = s.cfg.ID
			session = n.Session
		}
		keeper, why := st.PruneCandidate(ref, target, f, auto, before)
		if why != "" {
			return errors.New(why)
		}
		lock.Keep = keeper
		c := &st.Catalog
		digest = c.Versions[ref].Digest
		shared = false
		for other, v := range c.Versions {
			if other != ref && v.Digest == digest {
				if r, ok := v.Replicas[target]; ok && !r.Reference() {
					shared = true
				}
			}
		}
		if c.Pruning == nil {
			c.Pruning = map[string]control.Protection{}
		}
		c.Pruning[digest] = lock
		return nil
	})
	if err != nil {
		return "", err
	}
	if remote {
		// A lost write reply may mean that the delete was already granted.
		// Only release an unused lock. A delivered grant must be reconciled.
		defer s.releaseUnusedProtection(lock, digest)
	}
	finish := func(remove bool) error {
		return s.record(ctx, func(st *control.State, f control.Fleet) error {
			if st.Catalog.Pruning[digest] != lock {
				return errors.New("cleanup ownership changed")
			}
			if remove {
				delete(st.Catalog.Versions[ref].Replicas, target)
			}
			delete(st.Catalog.Pruning, digest)
			return nil
		})
	}
	body, err := s.peerGet(ctx, lock.Keep, "keep/"+digest+"?lock="+lock.ID)
	var got string
	if err == nil {
		err = json.NewDecoder(body).Decode(&got)
		body.Close()
	}
	if err != nil || got != digest {
		return "skipped: keeper not verified", finish(false)
	}
	if !shared && remote {
		op := &control.StorageOperation{ID: lock.ID, Kind: "delete", Ref: ref, Digest: digest, Session: session}
		if _, err := s.remoteOperation(ctx, target, op); err != nil {
			return "", err
		}
		return api.RemovedReplica, nil
	}
	if !shared {
		if err := s.storage.DeleteManaged(digest); err != nil {
			return "", err
		}
	}
	return api.RemovedReplica, finish(true)
}

func (s *server) releaseUnusedProtection(lock control.Protection, digest string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = s.record(ctx, func(st *control.State, _ control.Fleet) error {
		if st.Catalog.Pruning[digest] != lock || deletionPending(st, lock) {
			return errors.New("protection already settled or in use")
		}
		delete(st.Catalog.Pruning, digest)
		return nil
	})
}

func deletionPending(st *control.State, lock control.Protection) bool {
	op := st.Storage[lock.Target]
	return op != nil && op.ID == lock.ID && op.Result == nil
}

func finishCopy(st *control.State, t *control.Transfer, err error) {
	c := &st.Catalog
	t.Done = true

	if err == nil {
		origin := "manual"
		if t.Job != "" {
			origin = "auto"
		}
		err = c.Register(t.Target, t.Ref, t.Digest, c.Versions[t.Ref].Size, control.Replica{Origin: origin, LastUsed: time.Now().Unix()})
	}
	if err != nil {
		t.Error = err.Error()
		t.ErrorCode = diagnostic.Code(err, "")
		if j := st.Jobs[t.Job]; j != nil && j.Result == "" {
			if j.Rejected == nil {
				j.Rejected = map[string]string{}
			}
			j.Rejected[t.Target] = "transfer: " + t.Error
			j.Problem = "transfer failed: " + t.Error
		}
	}
}
