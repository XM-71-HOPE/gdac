package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/local"
	"gdac/internal/packages"
	"golang.org/x/sys/unix"
)

type stream struct{ io.ReadCloser }

// Fetch publishes a verified output tree under a new local name. Partial
// files stay in private staging. Existing user files are never replaced.
func (c *Client) Fetch(ctx context.Context, node, job, dest string) error {
	return c.ExportJob(ctx, node, job, "", dest)
}

func (c *Client) ExportJob(ctx context.Context, node, job, subdir, dest string) error {
	if !identity.ValidName(job) || dest == "" {
		return errors.New("expected a job and new output directory")
	}
	path := "/v1/outputs/" + job
	if subdir != "" {
		if !domain.OutputPath(subdir) {
			return errors.New("expected a relative output subdirectory")
		}
		path += "/subtree?path=" + url.QueryEscape(subdir)
	}
	return exportTree("", dest, "", func(query string, out any) error {
		if subdir != "" && query != "" {
			query = "&" + strings.TrimPrefix(query, "?")
		}
		return c.call(ctx, node, path+query, nil, out)
	})
}

// The replica host serves bytes directly. Pin them to the digest obtained
// separately from a voter, even when the host is an entry or a worker.
func (c *Client) ExportPackage(ctx context.Context, node, addr, ref, digest, subdir, dest string) error {
	if !identity.ValidName(node) || addr == "" || !packages.DigestOK(digest) {
		return errors.New("invalid replica")
	}
	return exportTree(subdir, dest, digest, func(query string, out any) error {
		path := "/v1/exports/" + digest + "?ref=" + url.QueryEscape(ref)
		if query != "" {
			path += "&" + strings.TrimPrefix(query, "?")
		}
		return c.request(ctx, node, addr, path, nil, out, nil)
	})
}

func exportTree(subdir, dest, expected string, get func(string, any) error) error {
	if dest == "" || subdir != "" && !domain.OutputPath(subdir) {
		return errors.New("expected a new destination and a relative subdirectory")
	}
	path, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("destination already exists or is inaccessible")
	}

	var m packages.Manifest
	if err := get("", &m); err != nil {
		return err
	}
	digest, _, err := m.Identify()
	if err != nil {
		return err
	}
	if expected != "" && expected != digest {
		return errors.New("package manifest does not match catalog")
	}
	prefix := ""
	if subdir != "" {
		prefix = subdir + "/"
		selected := packages.Manifest{}
		found := false
		for _, e := range m {
			if e.Path == subdir && e.Dir {
				found = true
			}
			if strings.HasPrefix(e.Path, prefix) {
				e.Path = strings.TrimPrefix(e.Path, prefix)
				selected = append(selected, e)
			}
		}
		if !found {
			return errors.New("no such subdirectory")
		}
		m = selected
		digest, _, err = m.Identify()
		if err != nil {
			return err
		}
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
		err := get(fmt.Sprintf("?file=%s&size=%d", url.QueryEscape(prefix+e.Path), e.Size), &body)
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
