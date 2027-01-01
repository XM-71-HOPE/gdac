package runcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"time"
)

// Keep the refresh endpoint local to the daemon account. A filesystem socket
// also works across network namespaces. The directory FD avoids sun_path's
// short pathname limit for deeply nested deployment roots.
func socketPath(dir string) (string, *os.File, error) {
	d, err := os.Open(dir)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("/proc/self/fd/%d/runtime.sock", d.Fd()), d, nil
}

// Listen runs under the node's exclusive daemon lock. One request at a time,
// never accept a path, configuration change or command line from the caller.
func (m *Monitor) Listen(ctx context.Context, dir string) (func(), error) {
	path, d, err := socketPath(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("expected a local runtime socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		l.Close()
		return nil, err
	}
	l.SetUnlinkOnClose(false)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := l.AcceptUnix()
			if err != nil {
				return
			}
			conn.SetReadDeadline(time.Now().Add(time.Second))
			var target string
			if json.NewDecoder(io.LimitReader(conn, 128)).Decode(&target) == nil && (target == "--all" || slices.Contains(Names(), target)) {
				r := m.Refresh(ctx, target)
				conn.SetWriteDeadline(time.Now().Add(time.Second))
				_ = json.NewEncoder(conn).Encode(r)
			}
			conn.Close()
		}
	}()
	return func() { cancel(); l.Close(); <-done; _ = os.Remove(dir + "/runtime.sock") }, nil
}

func Request(ctx context.Context, dir, target string) (Report, error) {
	path, d, err := socketPath(dir)
	if err != nil {
		return Report{}, err
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var dial net.Dialer
	conn, err := dial.DialContext(ctx, "unix", path)
	if err != nil {
		return Report{}, fmt.Errorf("contact local gdacd for runtime check: %w", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(target); err != nil {
		return Report{}, err
	}
	var r Report
	err = json.NewDecoder(io.LimitReader(conn, 16384)).Decode(&r)
	return r, err
}
