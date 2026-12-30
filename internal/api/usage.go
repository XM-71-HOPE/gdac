package api

import (
	"context"

	"gdac/internal/diagnostic"
	"gdac/internal/packages"
)

type StorageUsage struct {
	packages.Usage
	Node      string `json:"node"`
	Limit     *int64 `json:"limit_bytes"`
	Available int64  `json:"available_bytes"`
	Over      int64  `json:"over_limit_bytes"`
	Endpoint  string `json:"endpoint,omitempty"`
}

func NewStorageUsage(node string, usage packages.Usage, limit int64) StorageUsage {
	r := StorageUsage{Usage: usage, Node: node, Available: usage.Free}
	if limit > 0 {
		r.Limit = &limit
		r.Available = min(usage.Free, max(0, limit-usage.Used))
		r.Over = max(0, usage.Used-limit)
	}
	return r
}

// Validate the snapshot before rendering it. A remote node's self-report
// is informational only, never a grant for a write or a placement.
func (r StorageUsage) validFor(node string) bool {
	if r.Node != node || r.Endpoint != "" || r.Used < 0 || r.Free < 0 || len(r.Breakdown) != len(packages.UsageCategories()) {
		return false
	}
	left := r.Used
	for _, name := range packages.UsageCategories() {
		n, ok := r.Breakdown[name]
		if !ok || n < 0 || n > left {
			return false
		}
		left -= n
	}
	var limit int64
	if r.Limit != nil {
		limit = *r.Limit
		if limit <= 0 {
			return false
		}
	}
	want := NewStorageUsage(node, r.Usage, limit)
	return left == 0 && r.Available == want.Available && r.Over == want.Over
}

func (c *Client) StorageUsage(ctx context.Context, via, target string) (StorageUsage, error) {
	var r StorageUsage
	if err := c.Call(ctx, via, "/v1/storage", StorageAction{Kind: "usage", Target: target}, &r); err != nil {
		return StorageUsage{}, err
	}
	if r.Node == target && r.Endpoint != "" {
		addr := r.Endpoint
		r = StorageUsage{}
		if err := c.request(ctx, target, addr, "/v1/storage-usage", nil, &r, nil); err != nil {
			return StorageUsage{}, err
		}
	}
	if !r.validFor(target) {
		return StorageUsage{}, diagnostic.Errorf("invalid_response", "node did not report consistent storage usage, check connectivity and daemon versions")
	}
	return r, nil
}
