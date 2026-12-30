package api

import (
	"context"
	"errors"

	"gdac/internal/config"
)

type Roots struct {
	Node     string              `json:"node"`
	Roots    config.PackageRoots `json:"roots"`
	Endpoint string              `json:"endpoint,omitempty"`
}

// Resolve a detached target on the selected voter. Just as for export, the
// original client authenticates directly and the host rechecks that grant.
func (c *Client) PackageRoots(ctx context.Context, via, target string) (Roots, error) {
	var r Roots
	if err := c.Call(ctx, via, "/v1/storage", StorageAction{Kind: "roots", Target: target}, &r); err != nil {
		return Roots{}, err
	}
	if r.Node == target && r.Endpoint != "" {
		addr := r.Endpoint
		r = Roots{}
		if err := c.request(ctx, target, addr, "/v1/package-roots", nil, &r, nil); err != nil {
			return Roots{}, err
		}
	}
	if r.Node != target || r.Roots == nil || r.Endpoint != "" {
		return Roots{}, errors.New("node did not report package roots, check connectivity and daemon versions")
	}
	return r, nil
}

// Only the host's own node identity may ask the voter to invalidate its links.
// This operation can never add permissions on any host.
type WithdrawRoot struct {
	Node      string
	Path      string
	Remaining config.PackageRoots
	Force     bool
}
type RootImpact struct {
	Affected []string `json:"affected"`
	Applied  bool     `json:"applied"`
}
