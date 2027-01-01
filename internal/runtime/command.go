// Package runtime manages durable per-command evidence and job-private
// sessions. A detached copy of the daemon owns each execution unit.
package runtime

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"gdac/internal/identity"
	"gdac/internal/local"
	"golang.org/x/sys/unix"
)

type Backend struct {
	Root           string
	native         bool
	physicalWorker bool
	authorized     *gpuPolicy
	gpuProblem     error
	localLab       bool
	localGPU       bool
	Node           string
}

type Session struct {
	UnixGPU   *gpuPolicy   `json:",omitempty"`
	IPC       string       `json:",omitempty"`
	Unix      *jobIdentity `json:",omitempty"`
	ReadOnly  bool         `json:",omitempty"`
	Job       string
	Attempt   string
	Node      string
	Instance  string
	Runtime   string
	Work      string
	Outputs   string
	Tmp       string
	Inputs    map[string]string
	GPUs      []string
	Container string

	createdScratch directoryID // captured before container start, never read from metadata
}

type Command struct {
	ID      string
	Script  string
	Reason  string
	Session Session
}

type Status struct {
	WatcherPID int
	ID         string
	Attempt    string
	Started    bool
	Done       bool
	Exit       int
	Detail     string
	Unknown    bool
}

func (b Backend) commandDir(id string) (string, error) {
	if !identity.ValidName(id) {
		return "", errors.New("invalid command ID")
	}
	return filepath.Join(b.Root, "commands", id), nil
}

// reserve makes duplicate execution impossible even when the first watcher
// dies before writing evidence. A partially written record remains unknown.
func (b Backend) reserve(id string) (string, error) {
	dir, err := b.commandDir(id)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return dir, err
	}
	return dir, local.SyncDir(parent)
}

func (b Backend) ExecCommand(c Command) error {
	if c.Script == "" || c.Session.Node != b.Node || !identity.ValidName(c.Session.Attempt) {
		return errors.New("invalid command or session")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := b.checkBinding(c.Session); err != nil {
		return err
	}
	dir, err := b.reserve(c.ID)
	if errors.Is(err, os.ErrExist) {
		var old Command
		if err := local.Read(filepath.Join(dir, "request"), &old); err != nil || c.Session.Attempt != old.Session.Attempt || c.Script != old.Script || c.Reason != old.Reason {
			return errors.New("conflicting or incomplete command record")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err := local.Write(filepath.Join(dir, "request"), c); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	if c.Session.Unix != nil {
		return b.dispatchScoped(c, exe, log)
	}
	child := exec.Command(exe, "__watch", dir)
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	child.Stdout, child.Stderr = log, log
	child.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	if err := child.Start(); err != nil {
		return local.Write(filepath.Join(dir, "status"), Status{ID: c.ID, Attempt: c.Session.Attempt, Done: true, Detail: err.Error()})
	}
	go func() { _ = child.Wait() }()
	return nil
}

// SealCommand permanently rejects delivery of a previously unused ID.
func (b Backend) SealCommand(id, attempt, reason string) error {
	dir, err := b.reserve(id)
	if err != nil {
		return err
	}
	return local.Write(filepath.Join(dir, "status"), Status{ID: id, Attempt: attempt, Done: true, Detail: reason})
}

func (b Backend) InspectCommand(id string) (Status, error) {
	dir, err := b.commandDir(id)
	if err != nil {
		return Status{}, err
	}
	if _, err := os.Stat(dir); err != nil {
		return Status{}, err
	}
	s := Status{ID: id, Unknown: true}
	var record Status
	if err := local.Read(filepath.Join(dir, "status"), &record); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, err
	}
	if record.ID != id || record.Attempt == "" {
		return s, errors.New("execution identity mismatch")
	}
	if !record.Done {
		f, err := os.Open(filepath.Join(dir, "owner"))
		if err != nil {
			return s, err
		}
		defer f.Close()
		if !errors.Is(unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB), unix.EWOULDBLOCK) {
			return s, nil
		}
	}
	return record, nil
}

func (b Backend) TerminateCommand(id string) error {
	dir, err := b.commandDir(id)
	if err != nil {
		return err
	}
	return local.Write(filepath.Join(dir, "terminate"), true)
}

func (b Backend) LogsForCommand(id string, offset int64) ([]byte, int64, error) {
	dir, err := b.commandDir(id)
	if err != nil {
		return nil, offset, err
	}
	f, err := os.Open(filepath.Join(dir, "log"))
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	return data, offset + int64(len(data)), err
}

// HandleHelper must run before normal daemon option parsing.
func HandleHelper() {
	if len(os.Args) != 3 {
		return
	}
	var err error
	switch os.Args[1] {
	case "__gdac-scope", "__gdac-isolate":
		if os.Args[1] == "__gdac-scope" {
			err = scopeBroker(os.Args[2])
		} else if os.Args[2] == "probe-shm" {
			err = mountPrivateShm(0)
		} else {
			err = isolatedHelper(os.Args[2])
		}
	case "__watch":
		err = watch(os.Args[2])
	case "__inner":
		err = inner(os.Args[2])
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
