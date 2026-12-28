package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"slices"
	"time"

	"gdac/internal/identity"
)

const RelayReady = "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"

// Pin the inner TLS peer to a voter discovered independently of the relay.
// Never send node-local operations to an arbitrary relay destination.
func (c *Client) relay(ctx context.Context, entry, endpoint, path string, in, out any) error {
	switch path {
	case "/v1/storage":
		a, ok := in.(StorageAction)
		if !ok || a.Kind != "storage" {
			return errors.New("select a voting endpoint for this operation")
		}
	case "/v1/status", "/v1/network", "/v1/snapshot", "/v1/check", CheckDetails, "/v1/actions", "/v1/remove", "/v1/forget", "/v1/access", "/v1/invite":
	default:
		return errors.New("select a voting endpoint for this operation")
	}
	via, err := url.Parse(endpoint)
	if err != nil || via.Scheme != "https" || via.Host == "" {
		return errors.New("invalid relay address")
	}
	cfg, err := c.keys.TLS()
	if err != nil {
		return err
	}
	identity.RequirePeer(cfg, "node-"+entry)
	targets := c.endpoints()
	for _, id := range slices.Sorted(maps.Keys(targets)) {
		if id == entry || !identity.ValidName(id) {
			continue
		}
		tunnel := func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := tls.Dialer{Config: cfg, NetDialer: &net.Dialer{Timeout: 3 * time.Second}}
			conn, err := d.DialContext(ctx, "tcp", via.Host)
			if err != nil {
				return nil, err
			}
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			if _, err = fmt.Fprintf(conn, "POST /v1/relay/%s HTTP/1.1\r\nHost: %s\r\nContent-Length: 0\r\n\r\n", id, via.Host); err == nil {
				header := make([]byte, len(RelayReady))
				_, err = io.ReadFull(conn, header)
				if err == nil && string(header) != RelayReady {
					err = errors.New("relay refused tunnel")
				}
			}
			if err != nil {
				conn.Close()
				return nil, err
			}
			conn.SetDeadline(time.Time{})
			return conn, nil
		}
		err = c.request(ctx, id, targets[id], path, in, out, tunnel)
		if !errors.Is(err, errUnavailable) || ctx.Err() != nil {
			return err
		}
	}
	return fmt.Errorf("%w: no voter accessible via %s", errUnavailable, entry)
}
