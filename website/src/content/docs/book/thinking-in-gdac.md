---
title: Thinking in GDAC
description: Follow one experiment from its job file through a pause and a second attempt. See what GDAC can tell you about the result.
---

Yesterday you submitted [two training runs](/gdac/book/from-a-command-to-a-job/)
from one copy of `train.toml`. You paused the first one overnight
and resumed it this morning. By the time both runs finish, you have
two learning curves to compare and three training logs to look through.

Suppose there's a sudden jump in the loss. You'd like to know whether
it happened at the point where training resumed. To find out, you
need to identify the run, find its two logs and check what the
trainer saved between them.

## The job and the job file

Open `train.toml` after the second submission. It now contains the
higher learning rate, `0.001`. The original value, `0.0001`, is still
in the queue's record for `train-low-lr`. You can even rename the
file or take the machine you submitted it from offline, provided the
network has everything else it needs to run the job.

A job file is an ordinary text file you can edit and keep in version
control. When you submit it, the client reads the file, applies any
options you supplied on the command line and sends the resulting
request to GDAC. Once accepted, that request has a **job ID**.
Keep the full ID from the receipt. It's a convenient thing to put in
your experiment notes alongside the revision of your training code.

The following commands read an existing network. Replace `JOB_ID`
with the ID of the first run.

```sh
gdac jobs -a
gdac job JOB_ID
gdac --json job JOB_ID
```

The default job list shows open jobs. The `-a` includes earlier runs
that have already closed. The individual report shows the state and
any reported reason for waiting. In the JSON report, look at
`spec.commands.start` to find the command that belongs to this job.

While the job is open, you can usually type `gdac job train-low-lr`.
Names are unique among open jobs. Next week you can use the same name
again. The old ID will still identify this week's run.

There's a limit to what the submission captures. A package requirement
might allow several versions of a dataset. The job file records that
choice of range. Once execution starts, `inputs.dataset.version` in the
job report gives you the version the first attempt actually used.
Writing down the range alone would leave out a detail that matters
when you try to repeat the run.

## Follow the job across attempts

You paused the run with the lower learning rate. Before you left
yesterday, the trainer wrote a checkpoint, exited cleanly and gave
up the GPU. This morning you asked GDAC to resume it.

The old process is gone. Somewhere in yesterday's log is the last
step it completed. A new process starts up, reads the checkpoint and
continues with the next step. You can follow both processes under a
single job ID because GDAC keeps a record of each **attempt**.

| | First attempt | Second attempt |
| --- | --- | --- |
| Main command | `start` | `resume` |
| Initial state of the trainer | New experiment | Loaded from yesterday's checkpoint |
| Last thing the trainer does | Stops for the pause | Finishes training |
| Job ID | The one on your receipt | The same ID |
| Attempt ID | First ID | A new ID |

In `gdac --json job JOB_ID`, the entries in `attempts` each have
an `id`, a `node` and a `main` command record. In this example the first
entry also records the request to stop. The interrupt belongs to the
attempt it interrupted.

Here's where the two logs come in. With Operator access you can
read the second attempt's output with `gdac logs JOB_ID`. That's
the latest main command. For yesterday's log, take the value of
`attempts[0].main.id` from the JSON report and use it as the
second argument.

```sh
gdac logs JOB_ID COMMAND_ID
```

Use the **command ID** here. A single attempt can have several
commands, each with its own log. If the last line of yesterday's
training log says “Saved step 8400” and the first line today says
“Starting step 8401”, you know exactly where to look on the curve.

If you submit the file again under another name, GDAC creates a
new job. Even if you put the old resume command in its `start`
field, the new job will need some way to obtain the old checkpoint.

## What belongs to a job?

A useful place to see the difference is the working directory. In
Project A you can give every trainer the same filename for its latest
checkpoint. The complete address of that checkpoint includes the job
it belongs to.

| Path inside the command | What the next attempt sees |
| --- | --- |
| `inputs/dataset/` | The same selected package version, read-only |
| `outputs/latest.pt` | The file the previous attempt left there, if it saved one |
| `tmp/stop` | A fresh `tmp/` directory with no old stop request |

A pause gives the GPU back. It leaves the job's outputs on the
execution node. GDAC also keeps the environment instance needed to
resume there. For example, a library installed in the job's private
writable venv is still available when the next attempt starts.

Suppose the jump in loss was at step 8401. The log says the trainer
loaded the weights and step number but started with a fresh optimizer.
The checkpointing script never saved the optimizer state. You have a
hypothesis to test next time, even though GDAC did everything you asked.

There's another detail to keep in mind if you want to inspect the
checkpoint later. The trainer is free to overwrite `outputs/latest.pt`
as it goes. To keep the checkpoint from the pause, have your script
save a copy under a distinct name such as `outputs/step-8400.pt`.

If you're reading the job report on your laptop, the checkpoint is
still on the machine that ran the trainer. Once the job has closed
and released its resources, you can copy `outputs/` to your laptop.

```sh
gdac job export JOB_ID ./low-lr
```

You'll find the saved checkpoint at `./low-lr/step-8400.pt`. The copy
on the execution node stays where it was. On Alpha 1 or 2, the
[command for the same operation](/gdac/reference/commands/#reuse-a-jobs-outputs)
is `gdac fetch JOB_ID ./low-lr`.

## A request and its result

Saving a checkpoint can take minutes. You can see two different
answers about the same job during those minutes. In the JSON report,
`intent` may already be `pause` while `state` is still `interrupting`.

**Intent** records what you've asked GDAC to do. **State** describes
how far the job has got, given the reports GDAC has received. Both
values are useful. The first tells you that the request arrived.
The second tells you whether the trainer has stopped.

There can be a further delay before another job can have the GPU.
Even after the trainer exits, GDAC needs confirmation from the node
that the resources are available. See [Job Lifecycle](/gdac/book/job-lifecycle/#how-long-can-a-checkpoint-take)
for the steps you can observe during a pause.

A gap in the reports matters too. A job marked `unknown` could be
making progress on a machine that lost contact with the rest of the
network. GDAC keeps its claim on the resources while it waits for
evidence. Starting a replacement yourself could leave you with two
trainers doing the same work.

## Checking, planning and running

Before you submitted the experiment, `gdac check train.toml` found
that it fit on the workstation. An hour later it may still be waiting
there. The workstation has a 16 GiB GPU and the trainer asks for
12 GiB. A running job that can't yield is using 8 GiB.

The check considered the workstation at idle capacity. Its answer
would be the same whether the other job had a minute or a week to go.
A second check today also reads today's copy of `train.toml`, with
whatever edits you've made since the first submission.

A **plan** takes the current queue and commitments into account.
`gdac plan --live` shows how the scheduler would place jobs given
those facts. You can run it repeatedly without reserving a GPU or
changing your position. A different job may arrive between the
plan you read and the next scheduling decision.

### Ask one question at a time

| What you want to know | Where to look |
| --- | --- |
| Which online nodes could handle this file at idle capacity? | `gdac check FILE` |
| Which submissions did the network accept? | `gdac jobs -a` |
| What could start or resume now, and what would wait? | `gdac plan --live` |
| How far did this particular job get? | `gdac job JOB_ID` |
| What did its command print? | `gdac logs JOB_ID` |

The distinction also applies to packages. Adding `--auto-transfer`
to a check lets GDAC consider available sources. The check leaves
the data in place. The option on a submission permits GDAC to copy
packages when the [transfer conditions](/gdac/book/packages-and-replicas/#when-does-an-automatic-transfer-start)
are met.

## Resources and allocations

There's one more way for a GPU and a queue to tell different stories.
Watch a large training program start. It may spend several seconds
importing libraries before allocating memory on the GPU. During
that time a monitor can show an almost empty card.

If GDAC has already given the trainer 12 GiB on that 16 GiB card,
another trainer asking for 12 GiB can't count on the same space.
The first job has an **allocation**, a claim on particular resources
on that node. The memory monitor describes how much the process
has used so far. The allocation tells the scheduler what it has
promised the process room to use.

The claim can even outlive the process. If you pause training yourself,
GDAC gives up that claim after a successful pause and release. When
GDAC interrupts training for higher-priority work, it keeps the claim
so it can bring training back automatically. This is **preemption**.
In both cases the training process exits. The difference shows up in
what GDAC can offer the next person in the queue.

[Resources and Placement](/gdac/book/resources-and-placement/) explains
how GDAC selects the cards. [Preemption and Recovery](/gdac/book/preemption-and-recovery/)
explains how two jobs can take turns using the same capacity.

## Where GDAC's responsibility ends

The checkpoint example raises a question about the second run, too.
This one ran straight through. GDAC reports `succeeded`. You open the
metrics and find that the loss has been `NaN` since step 300.

The trainer ran to the end and returned zero. It wrote all the files
you asked for. As far as the shell was concerned, it succeeded. Your
experimental result may be useful too. Perhaps you've just found a
learning rate you can rule out.

For another project the same result could be disastrous. An evaluation
might be waiting to publish whichever model trained successfully.
Only you know whether a nonfinite loss should exclude this run.

If it should, have the trainer check the loss and exit with a nonzero
status, or supply a foreground `finalize` command that checks the
metrics and fails if they're unacceptable. A job that
[depends on success](/gdac/book/dependencies/) will then wait for that
check to pass. If the check fails, the dependent job stays blocked.

The same division of responsibility runs through the rest of GDAC.
You estimate the resources a program needs. GDAC uses the estimates
and observations to decide where it can run. You supply the commands
that save and load a checkpoint. GDAC arranges when to run them and
records their results. You decide which files count as a complete
model. GDAC keeps the files your commands put in `outputs/` on the
execution node.

A command's exit status is a small interface, but it lets you teach
the scheduler what success means for your project without teaching
it anything about loss functions.
