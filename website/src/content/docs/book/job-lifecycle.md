---
title: Job Lifecycle
description: Follow a job through a pause, a new attempt and an upload. Learn which commands run, when the job closes and when its GPU becomes available.
---

You want to upload the weights as soon as training finishes. On a
machine where you run everything by hand, it's tempting to write
`python train.py && python upload.py`. The shell will run the uploader
if the trainer exits successfully.

Now allow training to pause. Halfway through the run, you request a
checkpoint. The trainer saves it, exits with status 0 and leaves an
hour of work for tomorrow. The shell promptly uploads the half-trained
model.

GDAC knows why it asked the trainer to stop. If you give the uploader
its own `finalize` command, GDAC can save it for the end of the job.
Here is the commands section of a project that keeps its scripts in
the `code` input package. Its `on_failure` command sends a notification
when execution fails.

```toml
[commands]
start = "python inputs/code/train.py --out outputs/"
interrupt = "python inputs/code/checkpoint.py"
resume = "python inputs/code/train.py --resume outputs/"
finalize = "python inputs/code/upload.py outputs/"
on_failure = "python inputs/code/notify.py"
```

## Two exits, one upload

Both times the trainer exits, the shell sees the same result.
The job history has one extra piece of evidence the first time
around. The interrupt command confirmed a successful stop for a
pause. On the second attempt the trainer finished on its own.

| What happens | Attempt | Is the job closed? |
| --- | --- | --- |
| `start` begins training. | 1 | No |
| `interrupt` confirms the checkpoint. Training exits cleanly. | 1 | No, the job is paused. |
| `resume` loads the checkpoint from `outputs/`. | 2 | No |
| Training finishes normally. GDAC requests `finalize`. | 2 | No, the upload is pending. |
| The upload finishes successfully. | 2 | Yes, the job succeeded. |

The foreground upload is part of the job. If it takes ten minutes,
a dependent evaluation waiting for success will wait those ten minutes
too. Letting the command return immediately after handing the upload
to a background service would change what downstream jobs can count on.

An **attempt** groups one main command (`start` or `resume`) with
any interrupts and hooks for that execution. The job ID stays the
same throughout. A new attempt gets its own ID and fresh `tmp/`.
It can read the previous attempt's files in `outputs/`.

You choose the checkpoint format and how the scripts communicate.
In this example, `checkpoint.py` asks the trainer to save
its state and stop. It waits for confirmation before returning 0.
For a pause or preemption to succeed, GDAC also needs to see the
main command exit with status 0. A progress message, even `100%`,
can't establish either fact. To see a complete example with real
processes, [test a handoff](/gdac/guides/test-preemption/) on a
simulated card.

## What did you ask GDAC to do?

A job has one **intent** at a time. You can see it alongside the
observed **state** with `gdac --json job JOB_ID`. Substitute the
ID on the submission receipt. While the trainer writes its
checkpoint, you might see `intent` set to `pause` and `state` set
to `interrupting`.

| Request | Intent | What happens next |
| --- | --- | --- |
| `gdac submit FILE` | `run` | Enter the queue. |
| `gdac pause JOB` | `pause` | Sit out scheduling. Interrupt a running attempt and give up its reservation once release is verified. |
| `gdac resume JOB` | `run` | Compete for resources at the current priority with the original queue sequence. |
| `gdac cancel JOB` | `cancel` | End the job cooperatively. You can't undo an accepted cancellation. |

Suppose the checkpoint takes half a minute to write. In that time
you request a resume, then change your mind and pause again.
If GDAC hasn't authorized the resume yet, the job stays paused.
It finishes the interrupt already in progress and acts on the
latest intent. It won't start a second trainer just to pause it.

### When the last step and a pause coincide

A trainer may finish its last batch while the interrupt request is on
the way. If the main command finishes before GDAC authorizes the
interrupt, it can still complete normally. Once the pause has gone
through and both commands confirm a clean stop, GDAC records a pause,
even if the checkpoint happens to contain the last step.

Make `resume` work for that checkpoint too. It can load the saved
step, see that all batches are complete, finish any outstanding
validation and exit normally. GDAC can then run the uploader. The
scheduler never has to interpret the step counter.

### Which command runs after a pause?

If you paused the job before it ever ran, resuming it still runs
`start`. If it already ran, GDAC uses `resume` on the original node
with the same private environment and input versions. A manual
pause gives up the job's claim on the GPUs, so it may have to wait
for a suitable set on that node.

[Preemption](/gdac/book/preemption-and-recovery/) leaves the intent
at `run`. GDAC keeps the job's claim on its GPUs and arranges its
return automatically. Pausing a job that's already given way
withdraws that claim after verification. The job using the card
can keep running.

### One interrupt command, three reasons

Supply `interrupt` and `resume` together or leave both out. A job
without them can be paused or cancelled before its first start is
authorized. Once running, it can't give way, pause or cancel
cooperatively.

GDAC passes the reason to the interrupt script in
`GDAC_INTERRUPT_REASON`.

| Reason | What the script should do | After a successful stop |
| --- | --- | --- |
| `pause` | Leave a recoverable checkpoint. | Wait for your next request. |
| `preempt` | Leave a recoverable checkpoint. | Remain eligible for automatic recovery. |
| `cancel` | Stop and perform any cancellation cleanup. | Close as `cancelled`. |

All three skip `finalize`. Decide explicitly whether cancellation
should keep the checkpoint. Once the job closes, using that
checkpoint again takes a new job with access to the files.

**Cancelling a paused job can use the GPU again.** Suppose the
trainer ran and paused. Its process has already exited. GDAC
schedules a resume on the original node and requests the cancel
interrupt as soon as the new main command is running. The same
rule applies after preemption. Cancellation
gives the job no priority boost. Make sure your interrupt script can
handle a trainer that's still initializing.

For a queued job that never received permission to start, cancellation
can close it immediately. If a command may already have started,
GDAC has to find out what happened.

### How long can a checkpoint take?

Suppose your trainer can save only at the end of an epoch, eight
minutes from now. You can run `gdac pause JOB_ID` and close the
terminal once GDAC accepts the request. The interrupt script on the
node can spend those eight minutes waiting for the trainer to save.
GDAC sets no time limit on that script. The trainer and the script
decide how to signal that the checkpoint is safe to use.

If the wait seems long, run `gdac --json job JOB_ID` and look at
the last entry in `attempts`.

| What you see | What GDAC is waiting for |
| --- | --- |
| The latest entry in `stops` has `phase` set to `running` | The interrupt script is still running. Use its `id` with `gdac logs JOB_ID COMMAND_ID` to read its output. |
| The script succeeded and `main.phase` is still `running` | The trainer still has to exit. The job can show `running` again during this interval. |
| Both commands exited successfully and `released` is absent or false | GDAC still has to confirm resource release. Even a job marked `paused` can be at this step. |

In Alpha 3, `gdac job JOB_ID` and the dashboard also show
the current step. Before the script runs, GDAC can be waiting for
preflight, authorization or start confirmation. After it runs, distinguish
`waiting for main command to exit` from `waiting for resource verification`.
A successful interrupt alone doesn't make the card available.

If the node goes offline, these fields show the last reports GDAC
received. [Check the job state](#read-the-state-before-you-retry)
before taking further action.

## When does the card become free?

Suppose the upload takes ten minutes. The trainer has exited, and
a GPU monitor might show all 16 GiB free. GDAC still holds the
trainer's reservation. Your upload script could use the GPU again.
If training reserved 12 GiB, other jobs on this shared card can
use at most the remaining 4 GiB until the reservation clears.

To decide whether another job can start, keep the outcome and the
resource claim separate. A caller waiting for `closed` cares about the
first column of results. A caller waiting to reuse the GPU cares
about the last.

| Event | Job result | Resource claim |
| --- | --- | --- |
| Main command finishes normally with no `finalize`, or `finalize` succeeds | `succeeded` | Held until verified release. |
| `finalize` is still pending or running | Open, `finalizing` | Held throughout. |
| Main command fails during ordinary execution, or `finalize` fails | `failed` | Held through any failure hook and release checks. |
| Cooperative cancellation completes | `cancelled` | Held until verified release. |

The optional `on_failure` command runs at most once for an execution
failure. By the time `notify.py` starts, the job is already closed.
If the hook also fails, GDAC records that separately and keeps the
original result. Both `finalize` and `on_failure`
need approval from a voting majority before they can start. Once
GDAC enters finalization or failure handling, it rejects new pause,
resume and cancel requests.

As soon as GDAC records the upload failure, another machine can
run a report that [depends on closure](/gdac/book/dependencies/).
A job that needs more than the spare 4 GiB on this card must
wait for the reservation to clear.

## Read the state before you retry

Use the full ID, especially after the job closes. These commands
inspect records on a running network.

```sh
gdac job JOB_ID
gdac --json job JOB_ID
gdac jobs --closed -n 10
```

| State | What to check |
| --- | --- |
| `queued` | Read the waiting reason. A dependency, a missing input or a busy card can keep the job here. |
| `starting` | GDAC has assigned an attempt. Launch may still be pending. |
| `running` | GDAC has observed the main command running. |
| `interrupting`, `cancelling` | Check the interrupt result and whether the main command has stopped. |
| `paused`, `preempted` | A paused job waits for you. A preempted job is waiting to return. |
| `finalizing` | Check the completion command. |
| `unknown` | The last attempt may still be running. Preserve the original node's state and let GDAC reconcile it. |
| `succeeded`, `failed`, `cancelled` | The job is closed. Check the last attempt for outstanding hooks and release. |

In the JSON report, read `state` for the current view and `attempts`
for history. For example, an offline node can leave `main.phase`
at `running` while the job shows `unknown`. Starting another copy
could run the work twice. If the daemon crashed, restart it manually
on the original node with its existing state.

For the upload example, `gdac logs JOB_ID` shows the latest **main**
command. To read the uploader's output, copy `finalize.id` from the
last attempt and use `gdac logs JOB_ID COMMAND_ID`. Logs require
Operator or Admin access.

### What can you retry?

- **Preparation failed before launch.** GDAC can try another eligible
  node once it knows the command couldn't have started. If all
  candidates rejected preparation, fix the cause and use
  `gdac retry JOB` to reconsider those nodes.
- **Cancellation failed while training was still running.** The
  operation failed. The job remains open and `on_failure` doesn't
  run. Repeating `cancel` won't run the script again. Use
  `gdac retry-cancel JOB` only after confirming that it's safe to
  repeat the script. If GDAC has already seen training stop when
  the cancel script fails, the job closes as `failed`.
- **The job closed as failed.** If the resume or upload command
  failed, check which files it already wrote, repair the cause
  and submit a new job. `gdac retry` can't reopen a closed job.

`gdac kill JOB` is a separate force stop for active execution.
It skips cooperative checkpointing and can lose unsaved work.
GDAC never escalates a failed cancellation to a kill on its own.


## Choosing how to stop

Use `pause` if you intend to continue the same experiment. The job
stays open, its name remains in use, and its outputs and environment
stay with it. A higher-priority job can also ask it to give way
automatically, provided both jobs allow that handoff.

Use `cancel` when the experiment is over as far as you're concerned.
A cancelled job has a final outcome. Even if the interruption left a
perfectly usable checkpoint, continuing from it is a new experiment.
You decide how the new job obtains that file.

The difference matters to other jobs in the queue. An evaluation
waiting for the model and a report counting completed experiments
may want quite different things from the same trainer.
[Dependencies](/gdac/book/dependencies/) lets you express both.
