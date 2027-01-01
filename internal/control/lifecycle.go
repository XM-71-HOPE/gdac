package control

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

func (a *Attempt) AllDone() bool {
	for _, c := range a.Commands() {
		if !c.Done() {
			return false
		}
	}
	return true
}

// InputUnavailable identifies a failed GDAC admission check before the
// user command ever started. A later attempt may repair the locked inputs.
const InputUnavailable = "input unavailable before execution"

func (j *Job) assign(node string, gpus []string) *Attempt {
	id := fmt.Sprintf("%s-a%d", j.ID, len(j.Attempts)+1)
	kind := "start"
	if j.Started {
		kind = "resume"
	}
	a := &Attempt{ID: id, Node: node, GPUs: slices.Clone(gpus), Main: Command{ID: id + "-" + kind, Kind: kind, Phase: Planned}}
	a.Instance, a.Inputs = j.Instance, j.Inputs
	j.Attempts = append(j.Attempts, a)
	j.Revision++
	return a
}

func (j *Job) interrupt(reason string) {
	a := j.Latest()
	op := &Command{ID: fmt.Sprintf("%s-i%d", a.ID, len(a.Stops)+1), Kind: "interrupt", Reason: reason, Phase: Planned}
	a.Stops = append(a.Stops, op)
	a.StopFailed = false
}

func (a *Attempt) hook(kind string) *Command {
	return &Command{ID: a.ID + "-" + kind, Kind: kind, Phase: Planned}
}

// Grant is called only inside a leader transaction. The caller rechecks
// devices, session identity and resource reservations in the same snapshot.
func (s *State) Grant(j *Job, c *Command, live func(string) bool) error {
	a := j.Latest()
	if a == nil || a.Forgotten || !slices.Contains(a.Commands(), c) || c.Phase != Ready || c.Owner == "" || !live(a.Node) || a.Uncertain != "" || a.Kill {
		return errors.New("command not ready for a grant")
	}
	switch c.Kind {
	case "start", "resume":
		if j.Result != "" || j.Intent == Pause || (j.Intent == Cancel && !j.Started) {
			return errors.New("execution withdrawn")
		}
		if why := s.WaitingFor(j, live); why != "" {
			return errors.New(why)
		}
		if err := s.checkGPUGrant(j, a); err != nil {
			return err
		}
	case "interrupt":
		if a.Main.Phase != Running || c != a.Stop() || j.Spec.Commands.Interrupt == "" {
			return errors.New("interrupt target not running")
		}
		if c.Reason == "pause" && j.Intent != Pause || c.Reason == "cancel" && j.Intent != Cancel ||
			c.Reason == "preempt" && (j.Intent != Run || !domainCanYield(j)) {
			return errors.New("interrupt withdrawn")
		}
	case "finalize":
		if !a.Main.OK() || a.Interrupted != "" || j.Result != "" {
			return errors.New("cannot finalize")
		}
	case "on_failure":
		if j.Result != Failed {
			return errors.New("no job failure")
		}
	default:
		return errors.New("unknown command")
	}
	c.Phase = Granted
	j.Revision++
	return nil
}

func domainCanYield(j *Job) bool {
	return j.Spec.Commands.Interrupt != "" && (j.Spec.Preemptible == nil || *j.Spec.Preemptible)
}

// Report applies a node's durable evidence to exactly one operation. When an
// exit is observed before the running report it also establishes the start.
type Report struct {
	Attempt string
	Command string
	Owner   string
	Phase   Phase
	Code    int
	Detail  string
}

func (j *Job) Observe(r Report) error {
	a := j.Latest()
	if a == nil || a.Forgotten || a.ID != r.Attempt {
		return errors.New("stale attempt")
	}
	var op *Command
	for _, c := range a.Commands() {
		if c.ID == r.Command {
			op = c
			break
		}
	}
	if op == nil || r.Owner == "" {
		return errors.New("unknown command or executor")
	}
	if op.Owner != "" && r.Owner != op.Owner {
		return errors.New("different executor")
	}
	if op.Phase == r.Phase && op.Code == r.Code && op.Detail == r.Detail {
		if r.Phase == Running {
			a.Uncertain = ""
		}
		return nil
	}
	switch r.Phase {
	case Ready:
		if op.Phase != Planned {
			return errors.New("command no longer pending")
		}
	case Running, Exited:
		if op.Phase != Granted && !(r.Phase == Exited && op.Phase == Running) {
			return errors.New("no matching grant")
		}
		if op == &a.Main {
			j.Started = true
		}
	case Sealed:
		if op.Begun() || op.Done() {
			return errors.New("cannot seal an executed command")
		}
	default:
		return errors.New("invalid observation")
	}
	op.Phase, op.Owner, op.Code, op.Detail = r.Phase, r.Owner, r.Code, r.Detail
	a.Uncertain = ""
	j.Revision++
	j.advance()
	return nil
}

// close records the first terminal decision in the same snapshot as its
// outcome. A legacy result without a timestamp is already final.
func (j *Job) close(result Outcome) bool {
	if j.Result != "" {
		return false
	}
	j.Result, j.ClosedAt = result, time.Now().UnixMilli()
	if result != Succeeded {
		for ref, p := range j.Publications {
			if p.Status == Reserved {
				p.Status = Released
				j.Publications[ref] = p
			}
		}
	}
	return true
}

func (j *Job) fail(msg string) {
	if !j.close(Failed) {
		return
	}
	j.Problem = msg
	a := j.Latest()
	if j.Spec.Commands.OnFailure != "" && a != nil {
		a.OnFailure = a.hook("on_failure")
	}
}

// advance consumes confirmed evidence. A terminal job can retain a live
// allocation while on_failure or resource verification is outstanding.
func (j *Job) advance() {
	a := j.Latest()
	if a == nil || a.Released || j.Result != "" || a.Interrupted != "" || a.Uncertain != "" {
		return
	}
	m, stop := &a.Main, a.Stop()
	if a.Finalize != nil {
		if !a.Finalize.Done() {
			return
		}
		if a.Finalize.OK() {
			j.close(Succeeded)
		} else {
			j.fail("finalize failed")
		}
		return
	}
	if a.Kill {
		if a.AllDone() {
			j.close(Cancelled)
		}
		return
	}
	if m.Phase == Sealed {
		switch {
		case !j.Started && j.Intent == Cancel:
			j.close(Cancelled)
		case m.Detail == InputUnavailable || m.Detail == runtimeWithdrawn:
			j.Problem = m.Detail
			if j.Started {
				a.Interrupted = "pause"
				if len(j.Attempts) > 1 && j.Attempts[len(j.Attempts)-2].Interrupted == "preempt" {
					a.Interrupted = "preempt"
				}
			}
		case j.Started && m.Detail != "withdrawn before grant":
			j.fail("resume failed: " + m.Detail)
		case j.Started:
			a.Interrupted = "pause"
		case m.Detail != "withdrawn before grant":
			if j.Rejected == nil {
				j.Rejected = map[string]string{}
			}
			j.Problem = m.Detail
			if j.Problem == "" {
				j.Problem = "execution sealed before start"
			}
			j.Rejected[a.Node] = j.Problem
		}
		return
	}
	if stop != nil && !a.StopFailed {
		switch {
		case !stop.Done():
			// Preflight can still be withdrawn. Once granted, only an
			// executor can prove that the interrupt did not take effect.
			if m.Phase != Exited || !stop.Pending() {
				return
			}
			stop.Phase, stop.Detail = Sealed, "main exited first"
		case stop.OK():
			if m.Phase != Exited {
				return
			}
			switch {
			case stop.Reason == "cancel":
				j.close(Cancelled)
			case !m.OK():
				j.fail(m.Kind + " failed during interruption")
			default:
				a.Interrupted = stop.Reason
			}
			return
		case stop.Phase == Exited:
			switch {
			case m.Phase == Running:
				a.StopFailed = true
				j.Problem = stop.Reason + " interrupt failed, main still running"
			case stop.Reason == "cancel":
				j.fail("cancel interrupt failed")
			case !m.OK():
				j.fail(m.Kind + " failed")
			default:
				a.Uncertain = "unable to determine whether interruption succeeded"
			}
			return
		}
	}
	if m.Phase != Exited {
		return
	}
	if !m.OK() {
		j.fail(m.Kind + " failed")
		return
	}
	if j.Spec.Commands.Finalize != "" {
		a.Finalize = a.hook("finalize")
		return
	}
	j.close(Succeeded)
}

// reconcileIntent collapses unapproved user requests. It never replaces an
// in-flight interrupt with another command.
func (j *Job) reconcileIntent() {
	a := j.Latest()
	if a == nil || a.Forgotten || a.Uncertain != "" || a.Kill || a.Main.Phase != Running {
		return
	}
	stop := a.Stop()
	if stop != nil && !stop.Done() {
		if stop.Pending() && stop.Reason != "preempt" && stop.Reason != string(j.Intent) {
			stop.Phase, stop.Detail = Sealed, "withdrawn before grant"
		} else {
			return
		}
	}
	if (j.Intent == Pause || j.Intent == Cancel) && j.Spec.Commands.Interrupt != "" {
		if stop != nil && (stop.OK() || a.StopFailed && stop.Reason == string(j.Intent)) {
			return
		}
		j.interrupt(string(j.Intent))
	}
}
