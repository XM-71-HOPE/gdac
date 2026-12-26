package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
	"golang.org/x/sys/unix"
)

type stream struct{ io.ReadCloser }

// Fetch publishes a verified output tree under a new local name. Partial
// files stay in private staging. Existing user files are never replaced.
func (c *Client) Fetch(ctx context.Context, node, job, dest string) error {
	if !identity.ValidName(job) || dest == "" {
		return errors.New("expected a job and new output directory")
	}
	path, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("destination already exists or is inaccessible")
	}
	endpoint := "/v1/outputs/" + job
	var m packages.Manifest
	if err := c.call(ctx, node, endpoint, nil, &m); err != nil {
		return err
	}
	digest, _, err := m.Identify()
	if err != nil {
		return err
	}
	parent := filepath.Dir(path)
	temp, err := os.MkdirTemp(parent, ".gdac-fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	store := packages.Store{Root: temp}
	err = store.Receive(m, digest, func(_ int, e packages.Entry) (io.ReadCloser, error) {
		var body stream
		err := c.call(ctx, node, endpoint+fmt.Sprintf("?file=%s&size=%d", url.QueryEscape(e.Path), e.Size), nil, &body)
		return body.ReadCloser, err
	})
	if err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, store.Path(digest), unix.AT_FDCWD, path, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return local.SyncDir(parent)
}
