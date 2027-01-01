// Package executor turns committed grants into local runtime operations and
// reports evidence. It never infers a grant from an assignment or timeout.
package executor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/local"
	"gdac/internal/runtime"
)

var ErrChecking = errors.New("input verification in progress")

type Executor struct {
	Backend runtime.Backend
	Session string
	// Verify runs against fresh local facts before requesting and using a
	// grant. A transient inability to check capacity means wait, not failure.
	Verify func(*control.Job) error
	Inputs func(*control.Job) (map[string]string, error)
}

func script(j *control.Job, c *control.Command) string {
	x := j.Spec.Commands
	switch c.Kind {
	case "start":
		return x.Start
	case "resume":
		return x.Resume
	case "interrupt":
		return x.Interrupt
	case "finalize":
		return x.Finalize
	case "on_failure":
		return x.OnFailure
	}
	return ""
}

// The local grant is an additional restriction. It can never replace or
// enlarge the allocation approved by the control plane.
func validateAllocation(j *control.Job, s runtime.Session) error {
	if s.UnixGPU == nil {
		return nil
	}
	scope := j.Spec.Requires.Scope()
	if s.Unix == nil || j.Latest() == nil || scope != domain.ExclusiveGPU && scope != domain.ExclusiveNode || len(s.GPUs) != 1 || !slices.Equal(s.GPUs, j.Latest().GPUs) {
		return errors.New("dedicated GPU session does not match the exclusive allocation")
	}
	return nil
}

func (e *Executor) localSession(j *control.Job) (runtime.Session, error) {
	a := j.Latest()
	path := filepath.Join(e.Backend.Root, "sessions", a.ID, "session")
	var session runtime.Session
	if err := local.Read(path, &session); err == nil {
		if session.Job != j.ID || session.Attempt != a.ID || session.Node != e.Backend.Node {
			return session, errors.New("wrong session record")
		}
		return session, validateAllocation(j, session)
	} else if !errors.Is(err, os.ErrNotExist) {
		return session, err
	}
	inst, err := e.Backend.CheckInstance(j.Instance, j.ID)
	if err != nil {
		return session, err
	}
	paths, err := e.Inputs(j)
	if err != nil {
		return session, err
	}
	session, err = e.Backend.OpenSession(j.ID, a.ID, j.Instance, inst.Env.Runtime, paths, a.GPUs)
	if err != nil {
		return session, err
	}
	if err := validateAllocation(j, session); err != nil {
		return session, err
	}
	if err := local.Write(path, session); err != nil {
		return session, err
	}
	// Ownership must be established before running any user script. A
	// missing witness disables reclamation, never execution or release.
	if err := e.Backend.TrackScratch(session, a.Instance); err != nil {
		log.Printf("node %s: preserving unverified scratch for attempt %s: %v", e.Backend.Node, a.ID, err)
	}
	return session, nil
}

// Step is called repeatedly on new, majority-confirmed snapshots. The same
// external operation may be observed by many iterations and is never replayed.
func (e *Executor) Step(s *control.State) error {
	for _, id := range slices.Sorted(maps.Keys(s.Jobs)) {
		j := s.Jobs[id]
		a := j.Latest()
		if a == nil || a.Node != e.Backend.Node || a.Settled() {
			continue
		}
		if err := e.stepJob(j); err != nil {
			a.Uncertain = err.Error()
		}
	}
	return nil
}

func (e *Executor) stepJob(j *control.Job) error {
	a := j.Latest()
	for _, c := range a.Commands() {
		if c.Done() {
			continue
		}
		if err := e.stepCommand(j, a, c); err != nil {
			return err
		}
	}
	if !a.AllDone() || (a.Uncertain != "" && !strings.HasPrefix(a.Uncertain, "release pending: ")) {
		return nil
	}
	// An interrupt failure can leave an unresolved job. Never grant the
	// resource merely because the shell command returned.
	if j.Result == "" && a.Interrupted == "" && a.Main.Phase != control.Sealed {
		return nil
	}
	var session runtime.Session
	err := local.Read(filepath.Join(e.Backend.Root, "sessions", a.ID, "session"), &session)
	if err == nil {
		if session.Job != j.ID || session.Attempt != a.ID || session.Node != e.Backend.Node {
			return errors.New("session mismatch")
		}
		if err := validateAllocation(j, session); err != nil {
			return fmt.Errorf("release pending: %w", err)
		}
		if err := e.Backend.CloseSession(session); err != nil {
			return fmt.Errorf("release pending: %w", err)
		}
	} else if a.Main.Begun() || !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("release pending: %w", err)
	}
	a.Uncertain = ""
	if e.Verify != nil && e.Verify(j) != nil {
		return nil
	}
	a.Released = true
	return nil
}

func (e *Executor) stepCommand(j *control.Job, a *control.Attempt, c *control.Command) error {
	owner := c.Owner
	if owner == "" {
		owner = e.Session
	}
	report := func(phase control.Phase, code int, detail string) error {
		return j.Observe(control.Report{Attempt: a.ID, Command: c.ID, Owner: owner, Phase: phase, Code: code, Detail: detail})
	}
	if c.Pending() {
		if a.Kill || c.Kind == "interrupt" && a.Main.Done() {
			return report(control.Sealed, 0, "withdrawn before grant")
		}
		if c == &a.Main && e.Verify != nil && e.Verify(j) != nil {
			return nil
		}
		if _, err := e.localSession(j); err != nil {
			if errors.Is(err, ErrChecking) {
				return nil
			}
			return report(control.Sealed, 0, err.Error())
		}
		if c.Phase == control.Ready {
			// No valid grant exists yet. Changing the proposed owner and
			// approving an old request conflict in the same database record.
			c.Owner = e.Session
			return nil
		}
		return report(control.Ready, 0, "")
	}
	v, err := e.Backend.InspectCommand(c.ID)
	if errors.Is(err, os.ErrNotExist) {
		if c.Phase != control.Granted {
			return errors.New("missing evidence for previously running command")
		}
		seal := func(why string) error {
			if err := e.Backend.SealCommand(c.ID, a.ID, why); err != nil {
				return err
			}
			return report(control.Sealed, 0, why)
		}
		if a.Kill || (c == &a.Main && (j.Intent == control.Pause || j.Intent == control.Cancel && !j.Started)) {
			return seal("withdrawn before grant")
		}
		if owner != e.Session {
			return seal("original executor stopped before claiming the command")
		}
		if c.Kind == "interrupt" {
			main, err := e.Backend.InspectCommand(a.Main.ID)
			if err != nil {
				return err
			}
			if main.Done {
				return seal("main exited first")
			}
			if !main.Started || main.Unknown {
				return errors.New("cannot confirm interrupt target")
			}
		}
		if c == &a.Main {
			if e.Verify != nil && e.Verify(j) != nil {
				return nil
			}
			if _, err := e.Inputs(j); err != nil {
				if errors.Is(err, ErrChecking) {
					return nil
				}
				return seal(err.Error())
			}
		}
		session, err := e.localSession(j)
		if err != nil {
			return seal(err.Error())
		}
		if c == &a.Main {
			if err := e.Backend.CheckDedicatedGPU(session); err != nil {
				return seal("dedicated GPU preflight: " + err.Error())
			}
		}
		return e.Backend.ExecCommand(runtime.Command{ID: c.ID, Session: session, Script: script(j, c), Reason: c.Reason})
	}
	if err != nil {
		return err
	}
	if v.Unknown {
		return fmt.Errorf("%s: execution evidence pending", c.ID)
	}
	if v.Attempt != a.ID {
		return errors.New("command belongs to another attempt")
	}
	if a.Kill && !v.Done {
		return e.Backend.TerminateCommand(c.ID)
	}
	if v.Done {
		if !v.Started {
			return report(control.Sealed, 0, v.Detail)
		}
		return report(control.Exited, v.Exit, v.Detail)
	}
	if v.Started {
		return report(control.Running, 0, "")
	}
	return nil
}

// Prepare is separate from resource reservation. A timeout is reported to
// the coordinator, never interpreted as evidence of a training launch.
func (e *Executor) Prepare(ctx context.Context, i runtime.Instance) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	return e.Backend.PrepareInstance(ctx, i)
}
