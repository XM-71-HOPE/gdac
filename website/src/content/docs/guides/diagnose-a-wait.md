---
title: Why is my job waiting?
description: Read the evidence for a queued, suspended or unknown job without submitting another copy.
prev: false
next: false
---

Your job needs 8 GiB and a GPU monitor shows 10 GiB free.
Start with the job ID. That number on the monitor can't tell you
which promise GDAC made to another job.

All the commands below leave scheduling and job state alone.
Use a client with Viewer access or higher. Replace `JOB_ID` with
the full ID in your receipt.

## Find the last observation

```sh
gdac jobs -a
gdac job JOB_ID
```

If you submitted a while ago, look at closed jobs too. A new job
can have the same name. Check the **state** before trying to make
room for anything.

If `gdac logs JOB_ID` says `job has no attempts`, there's no execution
log to read yet. Look for the reason in `gdac job JOB_ID`. Submitting
a second copy could leave you with two runs when the queue moves.

| State | Next check |
| --- | --- |
| `queued` | Read the reason and compare nodes below. |
| `paused` | The job is sitting out the queue until someone requests a resume. |
| `preempted` | Look at the original node's reservations and the jobs it must wait for. |
| `unknown` | Restore contact with the original node. It could still be running. |
| Other states | Check the [lifecycle table](/gdac/book/job-lifecycle/#read-the-state-before-you-retry). The job may already be starting, stopping or closed. |

If the report names an unmet dependency, inspect **that ID** next.
A failed training job can leave its evaluation waiting indefinitely
for `success`. No amount of free memory will release that dependency.

On a development build, a successful producer can still have a failed
publication. In `gdac --json job PRODUCER_ID` look for `publish_failed`
under `publications`. See [how to retry just that output](/gdac/book/from-preprocessing-to-training/#what-if-publication-fails).

## Compare the candidates

```sh
gdac nodes
gdac plan --live
```

Read the waiting reason for this ID on **each** candidate. A fix
that works on one node is enough. Combining spare memory from one
machine with the inputs on another isn't a placement.

| Evidence | What would change the outcome? |
| --- | --- |
| No ready execution nodes | Check [membership, presence and resources](/gdac/book/nodes-and-networks/#is-the-machine-available) in that order. |
| A card is too small, or the requested set doesn't exist | Check the per-card budget, device model, labels and count. Even an idle node must match. |
| A package is missing | Look up the exact version or compatible range in `gdac package list`. Check where the replicas live. |
| Waiting for a preparation report | Check whether the eligible node can prepare this runtime. After a reported rejection, fix the cause before asking to retry. |
| A strict queue protects a card or host RAM | Look at earlier eligible requests on this node. Even a different GPU can share the RAM they need. |
| No authorized handoff fits | Check reservations, both preemption permissions and the priority of every job that would have to wait longer. |

If you have the original TOML and submission options, you can also
ask `gdac --json check FILE --details` whether the job could fit
**at idle capacity**. This is a new check of the file as it stands
today. The submitted job still has its own definition. Use
`--auto-transfer` on the check to investigate possible sources
without copying anything.

## Account for a missing 4 GiB

Suppose the card holds 16 GiB. A 6 GiB image job is using it, so the
monitor reports 10 GiB free. A 12 GiB trainer gave way to that job.
When the image job leaves, the trainer will need 12 GiB again.

An 8 GiB job could fit right now. It couldn't keep running alongside
the trainer when it returns. Only 4 GiB can be used without adding
a new wait. Unless the job can [delay that return](/gdac/book/preemption-and-recovery/#who-can-make-a-job-wait-longer),
it waits even if it outranks the image job.

To check the arithmetic, replace `desk` with the node ID.

```sh
gdac node inspect desk
gdac --json plan --live
```

In `nodes.desk.target`, a job's `waits_for` lists the jobs ahead of
its return. Compare the card's UUID with `nodes.desk.peak.vram`.
The plan reports bytes. The peak includes proposed decisions, so it
can change as jobs arrive or finish.

## Save one round

If the queue keeps moving, save one private snapshot. This writes
only to a fresh local directory.

```sh
case_dir=$(mktemp -d)
gdac snapshot > "${case_dir:?}/round.json" && gdac plan "$case_dir/round.json"
```

You can vary a request in a copy and rerun `gdac plan` offline.
A snapshot can expose identifiers, device details and preparation
errors. Keep it private and remove the temporary copy when finished.
Recheck the live job before acting on an old plan.
