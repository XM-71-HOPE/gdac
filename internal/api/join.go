package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"time"

	"gdac/internal/cluster"
	"gdac/internal/config"
	"gdac/internal/identity"
)

// Join confines an optional transport override to enrollment. Use the
// original HTTPS URL for hostname verification and pin each voter's ID.
// A definitive application rejection ends the attempt, even via a hint.
func (c *Client) Join(ctx context.Context, hint string, claim config.Claim, welcome *config.Welcome) error {
	if hint != "" && !cluster.ValidHost(hint) {
		return errors.New("invalid --try-connect host")
	}
	ids := slices.Sorted(maps.Keys(c.cfg.Endpoints))
	if i := slices.Index(ids, c.cfg.Default); i >= 0 {
		ids[0], ids[i] = ids[i], ids[0]
	} else {
		return errors.New("missing initial voter")
	}
	for _, id := range ids {
		u, err := url.Parse(c.cfg.Endpoints[id])
		if err != nil || !identity.ValidName(id) || u.Scheme != "https" || !cluster.ValidHost(u.Hostname()) || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("invalid invitation endpoint")
		}
		if p, err := strconv.Atoi(u.Port()); err != nil || p < 1 || p > 65535 {
			return errors.New("invalid invitation port")
		}
	}
	if hint != "" {
		dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			d := net.Dialer{Timeout: 2 * time.Second}
			return d.DialContext(ctx, network, net.JoinHostPort(hint, port))
		}
		// A blackholed hint must leave time to try the advertised endpoints.
		probe, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		for _, id := range ids {
			if probe.Err() != nil {
				break
			}
			err := c.request(probe, id, c.cfg.Endpoints[id], "/v1/join", claim, welcome, dial)
			if !errors.Is(err, errUnavailable) || ctx.Err() != nil {
				return err
			}
		}
	}
	err := c.Call(ctx, "", "/v1/join", claim, welcome)
	if errors.Is(err, errUnavailable) {
		return fmt.Errorf("cannot reach an available voting endpoint, check the network or use --try-connect HOST: %w", err)
	}
	return err
}
