package daemon

import (
	"context"
	"net/http"
	"path/filepath"

	"gdac/internal/api"
	"gdac/internal/diagnostic"
	"gdac/internal/packages"
)

const limitExceeded = "storage_limit_exceeded"

// Look up the effective policy at the destination after obtaining the
// receive lock. A queued write must not rely on its submitter's snapshot.
func (s *server) storageLimit(ctx context.Context) (int64, error) {
	st, _, err := s.state(ctx)
	if err != nil {
		return 0, err
	}
	p, ok := st.NodePolicies[s.cfg.ID]
	if !ok && !s.cfg.Kind().Votes() {
		return 0, diagnostic.Errorf("storage_unavailable", "voter did not confirm storage policy")
	}
	if p.StorageLimit == nil {
		return 0, nil
	}
	return *p.StorageLimit, nil
}

func (s *server) usage(ctx context.Context, limit int64) (api.StorageUsage, error) {
	dir, err := filepath.Abs(s.dir)
	if err != nil {
		return api.StorageUsage{}, err
	}
	u, err := packages.Measure(ctx, dir)
	if err != nil {
		return api.StorageUsage{}, diagnostic.Errorf("storage_unavailable", "cannot measure managed storage on %s: %v", s.cfg.ID, err)
	}
	return api.NewStorageUsage(s.cfg.ID, u, limit), nil
}

func (s *server) admitStorage(ctx context.Context, extra int64) error {
	limit, err := s.storageLimit(ctx)
	if err != nil || limit == 0 {
		return err
	}
	u, err := s.usage(ctx, limit)
	if err != nil {
		return err
	}
	return checkStorageLimit(s.cfg.ID, u.Used, limit, extra)
}

func checkStorageLimit(node string, used, limit, extra int64) error {
	// Compare by subtraction even for requests approaching MaxInt64.
	if limit > 0 && extra > 0 && extra > limit-used {
		return diagnostic.Errorf(limitExceeded, "storage limit exceeded on %s: %d bytes used, %d limit, %d additional bytes needed", node, used, limit, extra)
	}
	return nil
}

func (s *server) showUsage(w http.ResponseWriter, r *http.Request) {
	limit, err := s.storageLimit(r.Context())
	if err != nil {
		readError(w, err)
		return
	}
	usage, err := s.usage(r.Context(), limit)
	if err != nil {
		writeAPIError(w, err, 409)
		return
	}
	respond(w, usage)
}
