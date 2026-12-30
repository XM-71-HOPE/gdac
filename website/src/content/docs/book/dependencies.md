---
title: Dependencies
description: Choose between start, closed, success and running. See why cancelling a job can let another one start.
---

Suppose you want to compare two training runs. You've already
submitted both. As soon as the models are available, you'd like
a third job to evaluate them side by side.

You could give the evaluation a lower priority. But what if the
training jobs are still running when a third GPU becomes available?
The evaluation can get the card before either model exists.

Give the evaluation two **dependencies** instead. Suppose your
training jobs are still open under the names `baseline` and
`candidate`. Each uses a foreground `finalize` command that
publishes its model to a location the evaluation can read.

```sh
gdac submit compare.toml --require baseline:success --require candidate:success
```

The evaluation can even have the highest priority in the queue. Until
both runs succeed, it won't compete for a GPU. Once they do, its
priority matters again.

## Which event do you need?

Consider a single training run. You might want to start recording
GPU utilization when training starts, publish a score when it
succeeds, or count how many runs failed. Those tasks need different
facts about the same job.

| Condition | Becomes true when | Example use |
| --- | --- | --- |
| `--require train:start` | GDAC confirms the first actual launch. | Begin recording GPU utilization. |
| `--require train:success` | The job succeeds, including any foreground `finalize`. | Evaluate a published model. |
| `--require train:closed` or `--require train` | The job succeeds, fails or is cancelled. Even cancellation before launch counts. | Include the outcome in a report. |

**The default is `closed`.** The test is whether the job has a
final result. Each event, once recorded, belongs to that job for
good. [Pausing a job](/gdac/book/job-lifecycle/) ends a running
attempt without closing the job. Its `start` event still counts.

A launch request alone doesn't count as `start`. An attempt that
exits quickly can still establish it, even if you never caught the
job in `running`. A job stuck preparing its environment for the
first time has reached none of the three events.

### Writing the same rule in TOML

In a [job file](/gdac/reference/job-file/), put the equivalent
conditions for the comparison at the top, before the first table.

```toml
require = ["baseline:success", "candidate:success"]
```

Use `require` for job events and `[requires]` for resources and
inputs. Command-line conditions add to the ones in the file.
**All of them must hold.** The [placement rules](/gdac/book/resources-and-placement/#placement-order)
still apply, and each job gets its own `outputs/` directory. You'll
need to arrange how the comparison reads both models. Adding
`:success` doesn't transfer any files.

### Follow the IDs

GDAC resolves every reference when it accepts the dependent job.
You can use an open name, a full ID or a unique ID prefix. The
referenced job must already exist. If you know the IDs, use them
directly to avoid a race with a fast run finishing or a name being
reused.

Suppose you rename `candidate` to `candidate-small`, then submit
another run called `candidate`. The comparison still waits for the
original run. You can see the bound IDs in `spec.require` in
`gdac --json job JOB_ID` for the comparison.

## One failure, two waiting jobs

Add a fourth job, `report`, to summarize how the comparison went.
It should run even if the comparison fails. While `compare` is
open, submit the report with the default event.

```sh
gdac submit report.toml --require compare
```

Now imagine `baseline` succeeds but the upload for `candidate`
fails. Will you get a report?

| What just happened | `compare` | `report` |
| --- | --- | --- |
| `baseline` succeeded. | Waiting for the other model. | Waiting for `compare:closed`. |
| `candidate` failed. | Blocked. That run can never succeed. | Still waiting. |
| You cancelled the blocked comparison. | Closed as `cancelled`. | Eligible to run. |

In the middle row, GDAC has no way to start the comparison.
It's still an open job. You can see it in `gdac jobs` and inspect
the reason with `gdac job compare`. Before cancelling it, consider
what else depends on its closure.

If you need a report on **both training runs** even when one fails,
you can avoid that wait altogether. Make the report depend on
`baseline:closed` and `candidate:closed` directly. If it needs a
score from a successful comparison, use `compare:success`.

## What if you need another job running?

A load test might need an inference server. A server that ran
yesterday and exited would satisfy `:start`. To require a running
server when GDAC authorizes the load test's first launch, use
`--when`.

```sh
gdac submit load-test.toml --when inference:running
```

You can combine `when` with `require`. Both bind to permanent IDs.
Here's the same condition at the top of a job file.

```toml
when = ["inference:running"]
```

| Point in time | `require` with `start` | `when` with `running` |
| --- | --- | --- |
| The server has never started. | Wait. | Wait. |
| GDAC confirms the server is running. | Satisfied. | Satisfied for now. |
| The server pauses before the load test gets permission to start. | Still satisfied. | Wait for it to run again. |
| The load test has started and the server exits. | No further action. | No further action. |

`running` is the only state accepted by `--when`. GDAC needs
current confirmation from the node to approve the first launch.
The server can still disappear a moment later. Your client needs
to check that it can reach the service and that the model has
finished loading.

If the load test gives way to a higher-priority job, GDAC won't
check `--when` again when it resumes. Put any reconnection logic
in the resume command. If the server closes **before** the initial
launch gets approval, the condition can never become true for
that ID.

If one job produces another's input, see
[From Preprocessing to Training](/gdac/book/from-preprocessing-to-training/).
On development builds you can declare the output as a package and
queue both jobs before the files exist.

## Can you interrupt the job you need?

Suppose inference uses 4 GiB of a 16 GiB GPU. A higher-priority
job called `render` needs 13 GiB. It can only fit by interrupting
inference. Could it start with `--require inference:start`?
What about `--when inference:running`?

Try both decisions offline. From the extracted release or source
directory with [GDAC on your path](/gdac/installation/), run the
following in Bash. These commands read a snapshot and leave the
file unchanged. They don't need a daemon or a GPU.

```sh
gdac plan examples/nested.json
```

This is the [nested preemption example](/gdac/book/preemption-and-recovery/#who-else-would-have-to-wait).
In a snapshot the planner receives jobs whose events already
hold. Inference has already started, so a `:start` requirement
would leave this plan unchanged. Look for `Interrupt inference`
followed by `Start render`.

Now ask the planner to keep inference running through the first
launch decision. A snapshot expresses that constraint with
`keep_running`. Use `when` in an actual job file.

```sh
sed 's/"id": "render"/"id": "render", "keep_running": ["inference"]/' examples/nested.json | gdac plan -
```

This time the plan says `Wait render`. Interrupting inference
would defeat the very condition needed to start the new job.
Raising the priority of `render` won't help. Finding another card
could.
