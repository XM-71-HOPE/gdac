---
title: Availability and Recovery
description: Follow a running job through a lost connection, calculate how many voters you need and recover without launching the same command twice.
next: false
---

At ten on Saturday morning, the evaluation on `lab` is halfway
through its test set. At ten past ten, the last line in the log is
still the same. You try to open the log again and can't connect to
`lab`. At home, `desk` has just started another job.

It's quite possible that both jobs are making progress. The two
machines have different information. The worker knows what happened
to its process. The workstation knows which commands the network
authorized and which results it has heard about so far.

To see what you can do next, follow one command across that gap.

## A decision and its result

Before a job starts, the scheduler can show you a plan. You can even
compute one from a file with `gdac plan` while every machine in the
network is off. To run the command, the network has to approve it.

The voting members agree on the start and the execution node receives
a **grant**, permission to start that particular command once. Then
the node can report what happened. Losing the connection at different
points has different consequences.

| Last thing to happen before contact was lost | What can happen on the worker |
| --- | --- |
| You saw a proposed start in a plan. | A plan alone gives the worker no permission to start. |
| The worker received a valid start grant. | It can still use that grant once while disconnected. |
| The evaluation started. | It can keep running and may even finish. |
| The evaluation exited successfully and an upload is due. | A new `finalize` command has to wait for its own approval. |

The same applies to a new `on_failure` command. An upload you put
*inside* the main script, on the other hand, is already part of the
command the worker was authorized to run. This is one reason to
[choose where a command ends](/gdac/book/job-lifecycle/) carefully.

The workstation may have received exactly the same last report in
several of these cases. A job can show `unknown` while GDAC tries
to establish what happened. Its allocation stays in place. Launching
another evaluation by hand could leave two processes uploading results
under the same name.

## How many votes do you have?

With `desk` as the only Compute and `lab` as a Worker, the workstation
has the network's only vote. As long as `desk` is up, it can approve
other work that fits at home. If the workstation goes down instead,
the rental may still be running your evaluation, but it can't approve
the next command.

It might seem natural to give both machines a vote. That would give
you two machines capable of leading the network. Now suppose the link
between them fails. Each sees one voter, itself. If that were enough,
both could decide to start the same queued job.

GDAC requires a **majority**. Any two majorities share at least one
voter. That overlap lets the voting protocol carry agreed decisions
across a change of leader. The smaller side of a split can't approve
work on its own.

### Count the members, including the ones you can't reach

Count every current voting member, take half, round down and add one.
Both `compute` and `voter` count. A new voting host joins as a learner
and only counts once promoted. A Worker or Entry never contributes a
vote, however many machines it can reach.

| Voting members | Votes needed | Voters you can lose and still have a majority |
| ---: | ---: | ---: |
| 1 | 1 | 0 |
| 2 | 2 | 0 |
| 3 | 2 | 1 |
| 4 | 3 | 1 |
| 5 | 3 | 2 |

If a network of three could simply leave unreachable machines out of
the count, the isolated machine would see a network of one. It could
authorize work at the same time as the other two. This is why losing
contact with a machine doesn't change membership.

For a network that should keep making decisions when `desk` goes down,
consider two more trusted, usually available machines. They can both
be Voters. They don't need GPUs. If those two can communicate, they
can elect a leader and approve work on `lab`. They still can't run
a job that requires a card on `desk`, supply a dataset whose only
copy is there or sign an invitation if `desk` holds the only signing
keys.

### What a new leader takes over

The new leader has the network's record of the evaluation, including
the permission already given to `lab`. It doesn't have the worker's
local log or an extra copy of the process. The worker can report back
when it reconnects. Until fresh reports arrive you may see less
capacity in `gdac status` than you did just before the election.

A surviving majority can choose a leader automatically. If a daemon
crashes, **you** restart it. These are different operations. In
particular, you don't have to start the old leader first when the
other voters already have a majority.

## Getting back in touch

Go back to the weekend network. Assume `desk` is up. From a client
with access, take a look at the membership, the most recent reports
and the job you submitted.

```sh
gdac network list
gdac nodes
gdac job JOB_ID
```

If you can see the job and `lab` is online, check the route from your
client to `lab` before concluding that the worker is down. You can
[read a status report through a relay](/gdac/book/nodes-and-networks/#choosing-where-to-ask)
even if the direct connection needed for logs is broken.

If `lab` stopped reporting, restore connectivity and check the original
machine. If its daemon stopped, use `gdac start` on that machine with
the same deployment directory. It holds the identity and execution
records GDAC needs to reconcile the attempt. Keep the existing
directory even if the first report is inconclusive.

Once the node reports again, inspect the same job ID. Here's the
evidence an Operator can look for in `gdac --json job JOB_ID`.

- The latest attempt's `main` record tells you what GDAC learned
  about the command itself. A newly reported exit may leave a
  completion command to run.
- The attempt's `released` flag records whether GDAC confirmed the
  release of resources. Look for `true`. The field can be absent
  while GDAC waits for confirmation, even on a closed job. You may
  briefly see `released: true` while the job still has an `allocation`.
  Wait for that allocation to disappear before exporting files.
- The job's result takes account of any required completion command.
  An evaluation can finish successfully and still fail the job if
  its upload fails.

If the watcher and its evidence were both lost, reconnecting alone
may never settle the question. GDAC retains the claim. Inspect the
original machine and any external effects before intervening.
`gdac retry` is for a [failed preparation](/gdac/book/job-lifecycle/).
It can't tell you whether an authorized command ran.

### If it was your terminal that lost the reply

Suppose the network is healthy but the laptop lost its connection
just after you pressed Enter on `gdac submit`. The submission might
have gone through. Look for the job with `gdac jobs -a`. Including
closed jobs matters for short commands.

If you chose a request ID before submitting, repeat the same request
with the same ID and unchanged input. A new request ID asks for
another job. See [One request, one job](/gdac/automation/scripts/#one-request-one-job)
for a complete example. Retrying a submission this way lets you
find the original job even if it has already finished.

## When a machine is gone for good

Normally you [retire a rental](/gdac/book/nodes-and-networks/#before-you-give-the-machine-back)
while you can still collect its files. If the provider has already
destroyed the instance, you may have no way to obtain a final report.

An Admin can choose to give up reconciliation with `gdac network forget`.
Read `gdac help network forget` and inspect the affected jobs,
dependencies and replicas before making this irreversible decision.
The network must still have its original majority. The member's
registration must have expired. An `unconfirmed` or `unavailable`
machine doesn't qualify. GDAC also protects the last Admin and voter.

Forgetting the machine changes what the rest of the network will do.

- Unresolved jobs assigned there, including suspended jobs, fail with
  `node_forgotten`. GDAC won't redispatch them or run new hooks for
  them. Prior results stay recorded.
- A [dependency](/gdac/book/dependencies/) on `:closed` can now let
  another job start. A dependency on `:success` stays blocked for a
  job that just failed.
- GDAC drops the machine's reservations and replica records. Package
  versions stay in the catalog, even if they have no remaining copy.
  Unfinished transfers involving the machine fail.

**The original process may still be running.** Forgetting a machine
can't stop a process on it, erase its disk or revoke certificates.
An attempt marked `forgotten` can still lack a `released: true` report.
Consider what the downstream job might do if the old process is
still writing files. If the machine could come back, give it a chance
to reconcile first.

## Preparing for the next outage

Three losses call for different preparations.

| What you lose | What you need to have kept |
| --- | --- |
| Access to all Admin clients | The current recovery code, an active device with its client key and a reachable majority. |
| The host that issues certificates | A protected, current backup of the network's signing authority. |
| Contact with a voting majority | Enough of the original voting members and their state to restore a majority. |

Admin recovery promotes the device you use and rotates the recovery
code. It leaves existing Admins in place. Use the standalone CLI and
`gdac help network recover`. Keep the code separate from device keys.
If the reply is lost, keep both the old and replacement codes until
you know which is current. The operation doesn't restore the signing
keys or replace lost votes.

For a planned upgrade, you have the luxury of choosing when work
stops. Finish important jobs and transfers first, record outstanding
IDs and [upgrade the network together](/gdac/installation/#upgrade-a-network).
Stopping a daemon can leave its jobs running. Restore the voting
majority with the new release, bring the other nodes back and allow
time for fresh reports before submitting more work.

When you open your laptop again on Monday, the evaluation may have
finished hours ago. The queue can tell you where it ran, which
inputs it used and how its commands ended. You can find the result
by the job ID you saved on Friday, even if you never saw the process
running. That's the useful part of giving the work a name that
outlives the terminal you started it from.
