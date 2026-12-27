package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gdac/internal/api"
	"gdac/internal/config"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// Keep a private retry key across a lost reply or failed write. Serialize
// requests for this ID in the same client directory, including after a crash.
func pendingInvite(dir, id string) (*os.File, []byte, error) {
	path := filepath.Join(dir, ".invite-"+id+".pending")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, nil, errors.New("another invitation for this node is in progress")
	}
	var info unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &info); err != nil {
		return nil, nil, err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Mode&0777 != 0600 || info.Nlink != 1 || !sameFile(f) {
		return nil, nil, errors.New("expected a private invitation retry file")
	}
	key := make([]byte, 32)
	switch info.Size {
	case 0:
		rand.Read(key)
		_, err = f.Write(key)
	case int64(len(key)):
		_, err = io.ReadFull(f, key)
	default:
		return nil, nil, errors.New("incomplete invitation retry file")
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		err = local.SyncDir(dir)
	}
	if err != nil {
		return nil, nil, err
	}
	ok = true
	return f, key, nil
}

func sameFile(f *os.File) bool {
	info, err := f.Stat()
	current, e := os.Lstat(f.Name())
	return err == nil && e == nil && os.SameFile(info, current)
}

// Reserve the requested name before signing. Never replace a file supplied
// by somebody else, or reuse an ID by deleting a network reservation.
func issueToFile(ctx context.Context, c *api.Client, node, dir, dest string, req config.InviteRequest) (config.Invitation, error) {
	var ticket config.Invitation
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ticket, fmt.Errorf("invitation output must be a new writable file: %w", err)
	}
	keep := false
	defer func() {
		if !keep && sameFile(out) {
			_ = os.Remove(dest)
		}
		out.Close()
	}()
	if err = local.SyncDir(filepath.Dir(dest)); err != nil {
		return ticket, err
	}
	pending, key, err := pendingInvite(dir, req.Machine.ID)
	if err != nil {
		return ticket, err
	}
	defer pending.Close()
	a, e1 := out.Stat()
	b, e2 := pending.Stat()
	if e1 != nil || e2 != nil || os.SameFile(a, b) {
		return ticket, errors.New("choose an output path outside the client retry files")
	}
	req.RetryKey = key
	if err = c.Call(ctx, node, "/v1/invite", req, &ticket); err != nil {
		return ticket, fmt.Errorf("%w. If registration is uncertain, retry with the same client and invitation options", err)
	}
	if err = json.NewEncoder(out).Encode(ticket); err == nil {
		err = out.Sync()
	}
	if err == nil && !sameFile(out) {
		err = errors.New("output path changed during issuance")
	}
	if err != nil {
		return ticket, fmt.Errorf("invitation registered but not saved: %w. Retry with the same client and invitation options and a new output path", err)
	}
	keep = true
	if err = out.Close(); err != nil {
		return ticket, fmt.Errorf("invitation registered, output unconfirmed: %w. Retry with the same client and invitation options and a new output path", err)
	}
	if sameFile(pending) {
		if err := os.Remove(pending.Name()); err != nil {
			return ticket, fmt.Errorf("invitation saved, but could not remove private retry file: %w", err)
		}
		if err := local.SyncDir(dir); err != nil {
			return ticket, fmt.Errorf("invitation saved, but could not confirm retry file cleanup: %w", err)
		}
	}
	return ticket, nil
}
