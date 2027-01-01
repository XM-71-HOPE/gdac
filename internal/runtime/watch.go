package runtime

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

// The watcher survives daemon shutdown. Its only input after launch is
// a durable, explicit termination request. Never infer exit from a PID.
func watch(dir string) error {
	owner, err := os.OpenFile(filepath.Join(dir, "owner"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer owner.Close()
	if err := unix.Flock(int(owner.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	var c Command
	if err := local.Read(filepath.Join(dir, "request"), &c); err != nil {
		return err
	}
	if c.ID != filepath.Base(dir) {
		return errors.New("wrong command directory")
	}
	status := Status{WatcherPID: os.Getpid(), ID: c.ID, Attempt: c.Session.Attempt}
	save := func() error { return local.Write(filepath.Join(dir, "status"), status) }
	seal := func(err error) error { status.Done = true; status.Detail = err.Error(); return save() }
	if err := save(); err != nil {
		return err
	}
	scoped := c.Session.Unix != nil
	if scoped {
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
			return seal(err)
		}
	}
	cmd, err := execution(c)
	if err != nil {
		return seal(err)
	}
	// Keep the root-owned log out of the untrusted process, even as
	// a writable inherited descriptor. Reap descendants before draining.
	cmd.Stderr = os.Stderr
	var drain chan struct{}
	var writer *os.File
	if scoped {
		r, w, err := os.Pipe()
		if err != nil {
			return seal(err)
		}
		writer = w
		defer w.Close()
		defer r.Close()
		cmd.Stderr = w
		drain = make(chan struct{})
		go func() { defer close(drain); _, _ = io.Copy(os.Stderr, r); _ = r.Close() }()
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return seal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return seal(err)
	}
	if err := cmd.Start(); err != nil {
		return seal(err)
	}
	if scoped {
		writer.Close()
		if err := json.NewEncoder(input).Encode(c); err != nil {
			input.Close()
			_ = cmd.Wait()
			return seal(err)
		}
	}
	// Only the inner reaper owns this stream. The shell gets /dev/null
	// for stdin and both user output streams go to the command log.
	events := make(chan string, 4)
	go func() {
		defer close(events)
		scan := bufio.NewScanner(output)
		for scan.Scan() {
			events <- scan.Text()
		}
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	sent, kill, finished := false, false, false
	for {
		select {
		case line, ok := <-events:
			if !ok {
				waitErr := cmd.Wait()
				if scoped {
					if err := reconcileChildren(kill); err != nil {
						status.Unknown = true
						status.Detail = err.Error()
						return save()
					}
					<-drain
					if finished && waitErr != nil {
						status.Unknown = true
						status.Detail = "command evidence ended abnormally"
						return save()
					}
				}
				switch {
				case !sent:
					return seal(fmt.Errorf("runtime setup failed: %v", waitErr))
				case finished:
					status.Done = true
				case kill && status.Started && (c.Session.Runtime != "docker" || containerStopped(c.Session.Container)):
					status.Done, status.Exit, status.Detail = true, 137, "terminated by user"
				default:
					status.Unknown = true
					status.Detail = "runtime ended without complete execution evidence"
				}
				return save()
			}
			switch {
			case line == "ready" && !sent:
				if _, err := os.Stat(filepath.Join(dir, "terminate")); err == nil {
					input.Close()
					continue
				}
				sent = true
				if _, err := io.WriteString(input, "G"); err != nil {
					return err
				}
			case line == "started" && sent:
				status.Started = true
				if err := save(); err != nil {
					return err
				}
			case line == "rejected" && !status.Started:
				sent = false
			case strings.HasPrefix(line, "exit ") && status.Started:
				code, err := strconv.Atoi(line[5:])
				if err != nil {
					return err
				}
				finished, status.Exit = true, code
			}
		case <-tick.C:
			if kill || !sent || finished {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, "terminate")); err == nil {
				if scoped {
					if err := cmd.Process.Kill(); err != nil {
						continue
					}
				} else if c.Session.Runtime == "docker" {
					if err := exec.Command("docker", "kill", c.Session.Container).Run(); err != nil {
						continue
					}
				} else if _, err := io.WriteString(input, "K"); err != nil {
					continue
				}
				kill = true
			}
		}
	}
}

// inner is the command's PID-namespace init on Linux. It waits for adopted
// descendants even if the foreground shell exits before its workers.
func inner(script string) error {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return err
	}
	fmt.Println("ready")
	var start [1]byte
	if _, err := io.ReadFull(os.Stdin, start[:]); err != nil || start[0] != 'G' {
		return errors.New("missing launch authorization")
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Println("rejected")
		return err
	}
	fmt.Println("started")
	if os.Getpid() == 1 {
		go func() {
			var b [1]byte
			if _, err := io.ReadFull(os.Stdin, b[:]); err == nil && b[0] == 'K' {
				os.Exit(137)
			}
		}()
	}
	_ = cmd.Wait()
	code := cmd.ProcessState.ExitCode()
	if code < 0 {
		code = 128 + int(cmd.ProcessState.Sys().(syscall.WaitStatus).Signal())
	}
	for {
		_, err := syscall.Wait4(-1, nil, 0, nil)
		if err == syscall.ECHILD {
			break
		}
		if err != nil && err != syscall.EINTR {
			return err
		}
	}
	fmt.Println("exit", code)
	return nil
}
