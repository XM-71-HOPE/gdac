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
	"slices"
	"strings"
	"time"

	"gdac/internal/config"
	"gdac/internal/control"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/scheduler"
)

type Status struct {
	Leader string                  `json:"leader"`
	Term   int64                   `json:"term"`
	Jobs   map[string]*control.Job `json:"jobs"`
	Fleet  control.Fleet           `json:"fleet"`
	Plan   scheduler.Plan          `json:"preview"`
}

type Log struct {
	Data []byte `json:"data"`
	Next int64  `json:"next"`
}

type Client struct {
	cfg  config.Client
	keys identity.Files
}

func Open(dir string) (*Client, error) {
	if dir == "" {
		return nil, errors.New("set GDAC_HOME or use --dir to select a client directory")
	}
	c := &Client{keys: identity.In(dir)}
	if err := local.Read(dir+"/config.json", &c.cfg); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) Call(ctx context.Context, node, path string, in, out any) error {
	if node != "" {
		return c.call(ctx, node, path, in, out)
	}
	// Storage paths and logs belong to one node. Replicated actions carry
	// the exact same request ID across attempts.
	err := c.call(ctx, c.cfg.Default, path, in, out)
	if path != "/v1/status" && path != "/v1/actions" && path != "/v1/check" {
		return err
	}
	for _, other := range slices.Sorted(maps.Keys(c.cfg.Endpoints)) {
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

func (c *Client) call(ctx context.Context, node, path string, in, out any) error {
	addr := c.cfg.Endpoints[node]
	if addr == "" {
		return fmt.Errorf("unknown endpoint %q", node)
	}
	cfg, err := c.keys.TLS()
	if err != nil {
		return err
	}
	identity.RequirePeer(cfg, "node-"+node)
	tr := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, TLSHandshakeTimeout: 3 * time.Second}
	h := http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if path == "/v1/storage" || strings.HasPrefix(path, "/v1/outputs/") {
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
	resp, err := h.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	if output, ok := out.(*stream); ok && resp.StatusCode == http.StatusOK {
		output.ReadCloser = resp.Body
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == 503 {
			return fmt.Errorf("%w: %s", errUnavailable, bytes.TrimSpace(b))
		}
		return fmt.Errorf("%s: %s", resp.Status, bytes.TrimSpace(b))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type StorageAction struct {
	Kind          string `json:"kind"`
	Path          string `json:"path,omitempty"`
	Ref           string `json:"ref,omitempty"`
	Target        string `json:"target,omitempty"`
	Enabled       bool   `json:"enabled,omitempty"`
	Auto          bool   `json:"auto,omitempty"`
	UnusedSeconds int64  `json:"unused_seconds,omitempty"`
	Apply         bool   `json:"apply,omitempty"`
}

type Cleanup struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
	Bytes  int64  `json:"bytes"`
}
