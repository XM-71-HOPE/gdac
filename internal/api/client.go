// Package api is the shared authenticated client for the CLI and TUI.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
	"gdac/internal/scheduler"
)

type Status struct {
	Members   map[string]cluster.Participant `json:"members,omitempty"`
	Health    map[string]NodeHealth          `json:"health,omitempty"`
	Access    cluster.Access                 `json:"access,omitempty"`
	Gateways  map[string]string              `json:"gateways,omitempty"`
	Endpoints map[string]string              `json:"endpoints,omitempty"`
	Leader    string                         `json:"leader"`
	Term      int64                          `json:"term"`
	Jobs      map[string]*control.Job        `json:"jobs"`
	Fleet     control.Fleet                  `json:"fleet"`
	Plan      scheduler.Plan                 `json:"preview"`
}

// NodeHealth is a display snapshot from a voter. Missing readiness means
// there is no execution role or no registration to sample.
type NodeHealth struct {
	Presence   string `json:"presence"`
	Readiness  string `json:"readiness,omitempty"`
	LastSeenAt int64  `json:"last_seen_at,omitempty"` // Unix milliseconds
}

type Log struct {
	Data []byte `json:"data"`
	Next int64  `json:"next"`
}

type Client struct {
	nextGateway atomic.Uint64
	cache       string
	known       atomic.Pointer[map[string]string]
	relayCache  string
	relays      atomic.Pointer[map[string]string]
	cfg         config.Client
	keys        identity.Files
}

func Open(dir string) (*Client, error) {
	if dir == "" {
		return nil, errors.New("set GDAC_HOME or use --dir to select a client directory")
	}
	c := &Client{keys: identity.In(dir)}
	if err := local.Read(dir+"/config.json", &c.cfg); err != nil {
		return nil, err
	}
	c.cache = dir + "/endpoints.json"
	var cached map[string]string
	if err := local.Read(c.cache, &cached); err == nil && len(cached) > 0 {
		c.known.Store(&cached)
	}
	c.relayCache = dir + "/relays.json"
	var relays map[string]string
	if local.Read(c.relayCache, &relays) == nil {
		c.relays.Store(&relays)
	}
	return c, nil
}

func (c *Client) DefaultEndpoint() string { return c.cfg.Default }

func (c *Client) endpoints() map[string]string {
	if p := c.known.Load(); p != nil {
		return *p
	}
	return c.cfg.Endpoints
}

// Cache only discovery hints. Peer authorization always uses the original
// client trust root and the exact requested node identity.
func (c *Client) remember(out any) {
	var endpoints map[string]string
	var members map[string]cluster.Participant
	switch v := out.(type) {
	case *Status:
		endpoints = v.Gateways
		members = v.Members
	case *map[string]cluster.Participant:
		endpoints = cluster.Network{Nodes: *v}.Gateways()
		members = *v
	}
	if len(endpoints) > 0 && !maps.Equal(endpoints, c.endpoints()) {
		copy := maps.Clone(endpoints)
		c.known.Store(&copy)
		_ = local.Write(c.cache, copy)
	}
	// Entries are only transport hints for explicit --via requests. Never
	// mix them into the voter set used for failover or the inner TLS peer.
	if members != nil && c.relayCache != "" {
		entries := make(map[string]string)
		for id, p := range members {
			if p.Phase == cluster.Active && p.Kind() == cluster.Entry {
				entries[id] = p.API
			}
		}
		if old := c.relays.Load(); old == nil || !maps.Equal(*old, entries) {
			c.relays.Store(&entries)
			_ = local.Write(c.relayCache, entries)
		}
	}
}

const ErrorCodeHeader = "X-GDAC-Error-Code"

var validErrorCode = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")

const CheckDetails = "/v1/check?details=1"

func (c *Client) Call(ctx context.Context, node, path string, in, out any) error {
	if node != "" {
		return c.call(ctx, node, path, in, out)
	}
	if strings.HasPrefix(path, "/v1/worker/") || strings.HasPrefix(path, "/v1/entry/") {
		// A partitioned gateway can use the entire poll deadline. Remember
		// the next endpoint so that it gets a turn even after a timeout.
		ids := slices.Sorted(maps.Keys(c.endpoints()))
		next := c.nextGateway.Load()
		err := errUnavailable
		for range ids {
			id := ids[next%uint64(len(ids))]
			err = c.call(ctx, id, path, in, out)
			if !errors.Is(err, errUnavailable) {
				return err
			}
			next++
			c.nextGateway.Store(next)
			if ctx.Err() != nil {
				break
			}
		}
		return err
	}
	// Storage paths and logs belong to one node. Replicated actions carry
	// the exact same request ID across attempts.
	err := c.call(ctx, c.cfg.Default, path, in, out)
	switch path {
	case "/v1/snapshot", "/v1/status", "/v1/actions", "/v1/check", CheckDetails, "/v1/network", "/v1/invite", "/v1/join", "/v1/remove", "/v1/forget", "/v1/access", "/v1/recover":
	default:
		return err
	}
	for _, other := range slices.Sorted(maps.Keys(c.endpoints())) {
		if other == c.cfg.Default {
			continue
		}
		if !errors.Is(err, errUnavailable) || ctx.Err() != nil {
			break
		}
		err = c.call(ctx, other, path, in, out)
	}
	return err
}

var errUnavailable = errors.New("endpoint unavailable")
var ErrForbidden = errors.New("403 Forbidden")

func (c *Client) call(ctx context.Context, node, path string, in, out any) error {
	addr := c.endpoints()[node]
	if addr == "" && node != "" && node != c.cfg.Default {
		if cached := c.relays.Load(); cached != nil && (*cached)[node] != "" {
			return c.relay(ctx, node, (*cached)[node], path, in, out)
		}
		var nodes map[string]cluster.Participant
		if err := c.Call(ctx, "", "/v1/network", nil, &nodes); err != nil {
			return err
		}
		if p := nodes[node]; p.Phase == cluster.Active {
			if p.Kind() == cluster.Worker && !strings.HasPrefix(path, "/v1/logs/") && !strings.HasPrefix(path, "/v1/outputs/") {
				return diagnostic.Errorf("unsupported_operation", "worker does not provide a control endpoint")
			}
			if p.Kind() == cluster.Entry {
				return c.relay(ctx, node, p.API, path, in, out)
			}
			addr = p.API
		}
	}
	if addr == "" {
		return diagnostic.Errorf("unavailable", "%w: unknown endpoint %q", errUnavailable, node)
	}
	return c.request(ctx, node, addr, path, in, out, nil)
}

func (c *Client) request(ctx context.Context, node, addr, path string, in, out any, dial func(context.Context, string, string) (net.Conn, error)) error {
	cfg, err := c.keys.TLS()
	if err != nil {
		return err
	}
	identity.RequirePeer(cfg, "node-"+node)
	tr := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, TLSHandshakeTimeout: 3 * time.Second}
	if dial != nil {
		tr.DialContext = dial
	}
	h := http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if path == "/v1/worker/publication" || path == "/v1/storage" || path == "/v1/storage-usage" || strings.HasPrefix(path, "/v1/outputs/") || strings.HasPrefix(path, "/v1/exports/") {
		h.Timeout = 24 * time.Hour
	}
	method := http.MethodGet
	var body io.Reader
	if in != nil {
		method = http.MethodPost
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, addr+path, body)
	if err != nil {
		return err
	}
	// A transport failure after sending a mutation gives no evidence that
	// the action failed. Don't fall through to another voter on that basis.
	var sent atomic.Bool
	if mutating(path, in) {
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			WroteHeaders: func() { sent.Store(true) },
		}))
	}
	resp, err := h.Do(req)
	if err != nil {
		if sent.Load() {
			return unknownResult(err)
		}
		return diagnostic.Errorf("unavailable", "%w: %w", errUnavailable, err)
	}
	if output, ok := out.(*stream); ok && resp.StatusCode == http.StatusOK {
		output.ReadCloser = resp.Body
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		code := resp.Header.Get(ErrorCodeHeader)
		if !validErrorCode.MatchString(code) {
			code = ""
		}
		if a, ok := in.(StorageAction); ok && path == "/v1/storage" && code == ConfirmationRequired && (a.Kind == "link" || a.Kind == "import") && a.ExpectedDigest == "" {
			var preview Publication
			if json.Unmarshal(b, &preview) == nil && packages.DigestOK(preview.Digest) && preview.Size >= 0 && preview.Node == a.Target && preview.Ref == a.Ref {
				return diagnostic.Wrap(code, &preview)
			}
			return diagnostic.Errorf("invalid_response", "invalid publication preview")
		}
		if code == "result_unknown" {
			return unknownResult(errors.New(string(bytes.TrimSpace(b))))
		}
		err := fmt.Errorf("%s: %s", resp.Status, bytes.TrimSpace(b))
		fallback := "service_error"
		switch resp.StatusCode {
		case http.StatusServiceUnavailable:
			err = fmt.Errorf("%w: %s", errUnavailable, bytes.TrimSpace(b))
			fallback = "unavailable"
		case http.StatusForbidden:
			err = fmt.Errorf("%w: %s", ErrForbidden, bytes.TrimSpace(b))
			fallback = "forbidden"
		case http.StatusBadRequest:
			fallback = "invalid_argument"
		case http.StatusNotFound:
			fallback = "not_found"
		case http.StatusConflict:
			fallback = "conflict"
		}
		if code == "" {
			code = fallback
		}
		return diagnostic.Wrap(code, err)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		if sent.Load() {
			return unknownResult(err)
		}
		return diagnostic.Wrap("invalid_response", err)
	}
	c.remember(out)
	return nil
}

func unknownResult(err error) error {
	return diagnostic.Errorf("result_unknown", "request result unknown, check state before retrying: %w", err)
}

func mutating(path string, in any) bool {
	if path == "/v1/worker/withdraw-root" {
		return true
	}
	if in == nil || path == "/v1/check" || path == CheckDetails || strings.HasPrefix(path, "/v1/worker/") || strings.HasPrefix(path, "/v1/entry/") {
		return false
	}
	if a, ok := in.(StorageAction); ok {
		return a.Kind != "storage" && a.Kind != "roots" && a.Kind != "usage" && ((a.Kind != "gc" && a.Kind != "prune" && a.Kind != "forget") || a.Apply)
	}
	return true
}

type StorageAction struct {
	Broken         bool   `json:"broken,omitempty"`
	ExpectedDigest string `json:"expected_digest,omitempty"`
	Kind           string `json:"kind"`
	Path           string `json:"path,omitempty"`
	Ref            string `json:"ref,omitempty"`
	Target         string `json:"target,omitempty"`
	Enabled        bool   `json:"enabled,omitempty"`
	Auto           bool   `json:"auto,omitempty"`
	UnusedSeconds  int64  `json:"unused_seconds,omitempty"`
	Apply          bool   `json:"apply,omitempty"`
}

const ConfirmationRequired = "publication_confirmation_required"

type Publication struct {
	Node   string `json:"node"`
	Ref    string `json:"ref"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

func (p *Publication) Error() string {
	return fmt.Sprintf("Publish %s from %s (%d bytes)? Confirm the manifest with --expected-digest %s", p.Ref, p.Node, p.Size, p.Digest)
}

const RemovedReplica = "removed replica"

type Cleanup = control.Cleanup

// WorkerClient authenticates with a node leaf, never an operator credential.
func WorkerClient(dir string, n config.Node) (*Client, error) {
	c := &Client{keys: identity.In(dir + "/api"), cache: dir + "/gateways.json"}
	endpoints := n.Endpoints
	var saved map[string]string
	if local.Read(c.cache, &saved) == nil && len(saved) > 0 {
		endpoints = saved
	}
	if len(endpoints) == 0 {
		return nil, errors.New("non-voting node requires a trusted endpoint")
	}
	c.cfg = config.Client{Endpoints: endpoints, Default: slices.Sorted(maps.Keys(endpoints))[0]}
	return c, nil
}
func (c *Client) Gateway(id string) string { return c.endpoints()[id] }

func (c *Client) RememberGateways(endpoints map[string]string) {
	c.remember(&Status{Gateways: endpoints})
}

func Leave(ctx context.Context, dir string, n config.Node) error {
	if !n.Kind().Votes() {
		c, err := WorkerClient(dir, n)
		if err != nil {
			return err
		}
		return c.Call(ctx, "", "/v1/"+string(n.Kind())+"/leave", struct{}{}, new(bool))
	}
	c := &Client{cfg: config.Client{Default: n.ID, Endpoints: n.Endpoints}, keys: identity.In(dir + "/api")}
	var result any
	return c.Call(ctx, n.ID, "/v1/leave", struct{}{}, &result)
}
