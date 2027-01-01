package runtime

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// procfs files are per-process inodes. Rules for the reaper's maps
// cannot match those of a newly forked shell. Start a trusted unprivileged
// setup process in the session's signal scope, let it restrict itself,
// then replace it in place. Only the reaper reports lifecycle evidence.
func gpuReaper(c Command) error {
	if !c.Session.physicalCandidate() {
		return errors.New("invalid GPU session")
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	child := exec.Command(exe, "__gdac-isolate", "gpu-shell")
	child.Stdout, child.Stderr = os.Stderr, os.Stderr
	child.ExtraFiles = []*os.File{w}
	in, err := child.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	if err := child.Start(); err != nil {
		return err
	}
	w.Close()
	defer func() {
		in.Close()
		if child.ProcessState == nil {
			_ = child.Wait()
		}
	}()
	if err := writeLaunch(in, c); err != nil {
		return err
	}
	var event [1]byte
	if _, err := io.ReadFull(r, event[:]); err != nil || event[0] != 'R' {
		return errors.New("GPU shell could not establish its file policy")
	}
	fmt.Println("ready")
	if _, err := io.ReadFull(os.Stdin, event[:]); err != nil || event[0] != 'G' {
		return errors.New("missing launch authorization")
	}
	if _, err := in.Write(event[:]); err != nil {
		return err
	}
	in.Close()
	if _, err := io.ReadFull(r, event[:]); err != nil {
		return fmt.Errorf("lost GPU shell launch evidence: %w", err)
	}
	switch event[0] {
	case 'E':
		fmt.Println("rejected")
		return errors.New("GPU shell exec failed")
	case 'S':
		fmt.Println("started")
	default:
		return errors.New("invalid GPU shell launch evidence")
	}
	r.Close()
	_ = child.Wait()
	if child.ProcessState == nil {
		return errors.New("missing GPU shell exit evidence")
	}
	code := child.ProcessState.ExitCode()
	if code < 0 {
		code = 128 + int(child.ProcessState.Sys().(syscall.WaitStatus).Signal())
	}
	for {
		_, err := unix.Wait4(-1, nil, 0, nil)
		if errors.Is(err, unix.ECHILD) {
			break
		}
		if err != nil && !errors.Is(err, unix.EINTR) {
			return err
		}
	}
	fmt.Println("exit", code)
	return nil
}

// FD 3 is a private one-byte handshake with the reaper. The trusted
// prelude closes it before evaluating the user script. No job descriptor
// points at the watcher's control stream or durable evidence.
func gpuShell(script string) error {
	const ack = 3
	null, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(null)
	if _, err := unix.Write(ack, []byte{'R'}); err != nil {
		return err
	}
	var code [1]byte
	if _, err := io.ReadFull(os.Stdin, code[:]); err != nil || code[0] != 'G' {
		return errors.New("missing GPU shell authorization")
	}
	// A return after G but before successful exec proves a rejection.
	// Death without an acknowledgement is deliberately inconclusive.
	defer func() { _, _ = unix.Write(ack, []byte{'E'}) }()
	if err := unix.Dup3(null, 0, 0); err != nil {
		return err
	}
	if _, err := unix.FcntlInt(ack, unix.F_SETFD, 0); err != nil {
		return err
	}
	argv := []string{"/bin/sh", "-c", "printf S >&3 || exit 125\nexec 3>&-\n" + script}
	return unix.Exec(argv[0], argv, os.Environ())
}
