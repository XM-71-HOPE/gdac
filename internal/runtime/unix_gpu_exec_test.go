package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Only a disposable process enters this domain. No GPU, driver or daemon
// required. The test never reads or logs actual address ranges.
func TestUnixCommandProcScope(t *testing.T) {
	if os.Getenv("GDAC_MAPS_TEST_CHILD") != "" {
		abi, err := landlockABI()
		if err != nil {
			t.Fatal(err)
		}
		if err := confine(filePolicy(abi), func(fd int) error {
			for _, p := range []string{"/bin", "/usr/bin", "/lib", "/lib64", "/usr/lib", "/usr/lib64"} {
				if err := allowPath(fd, p, llRO, true); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			if err := allowPath(fd, "/dev/null", llRead|llWrite, true); err != nil {
				return err
			}
			return allowCommandMaps(fd)
		}); err != nil {
			t.Fatal(err)
		}
		// Use shell builtins for the first check. A plain fork must not
		// receive rules for a different PID, but a second exec must work.
		script := `set -eu
if (printf X >&3) 2>/dev/null; then exit 51; fi
: </proc/self/maps || exit 52
if /bin/sh -c ': </proc/self/maps' 2>/dev/null; then exit 53; fi
if ( : </proc/self/environ ) 2>/dev/null; then exit 54; fi
if ( : </proc/1/maps ) 2>/dev/null; then exit 55; fi
exec /bin/sh -c ': </proc/self/maps && echo same-pid'`
		if os.Getenv("GDAC_MAPS_TEST_CHILD") == "rejected" {
			script += "\x00"
		}
		t.Fatal(gpuShell(script))
	}
	if _, err := landlockABI(); err != nil {
		t.Skip(err)
	}
	for _, mode := range []string{"success", "no-grant", "rejected"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestUnixCommandProcScope$")
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"GDAC_MAPS_TEST_CHILD=" + mode, "PATH=/usr/bin:/bin", "LANG=C"}
			var logs bytes.Buffer
			cmd.Stdout, cmd.Stderr = &logs, &logs
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			cmd.ExtraFiles = []*os.File{w}
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			w.Close()
			var event [1]byte
			_, err = io.ReadFull(r, event[:])
			if err != nil || event[0] != 'R' {
				in.Close()
				t.Fatalf("no ready marker (%v): %v %s", err, cmd.Wait(), logs.String())
			}
			if mode != "no-grant" {
				if _, err := in.Write([]byte("G")); err != nil {
					t.Error(err)
				}
			}
			in.Close()
			rest, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			if mode == "rejected" {
				if err == nil || string(rest) != "E" || bytes.Contains(logs.Bytes(), []byte("same-pid")) {
					t.Fatalf("exec failure incorrectly reported: %v events %q logs %q", err, rest, logs.String())
				}
			} else if mode == "success" {
				if err != nil || string(rest) != "S" || logs.String() != "same-pid\n" {
					t.Fatalf("launch failed: %v events %q logs %q", err, rest, logs.String())
				}
			} else if err == nil || len(rest) != 0 || !bytes.Contains(logs.Bytes(), []byte("missing GPU shell authorization")) {
				t.Fatalf("unexpected no-grant outcome: %v events %q logs %q", err, rest, logs.String())
			}
		})
	}
}
