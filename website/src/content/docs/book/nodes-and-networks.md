---
title: Nodes and Networks
next: false
description: Choose which machines should run jobs and which should vote. Learn to distinguish membership, presence, readiness and client access.
---

Imagine you rent a GPU for the weekend. Now you can keep training
at home while you run evaluations on the rented machine. On Monday
morning you want to give the machine back.

If adding a second computer took two votes to make every decision,
returning it on Monday would also put your home queue out of action.
You'd need the machine you'd just given back to approve the next job.

You can avoid that particular problem on Friday, when you decide
what the new machine should do.

## Who runs jobs? Who votes?

A **node** can have either responsibility, both or neither. GDAC
calls that choice the node's **role**.

| Role | Runs jobs | Votes | One reason to choose it |
| --- | --- | --- | --- |
| `compute` | Yes | Yes | Your own workstation can run a network by itself. |
| `worker` | Yes | No | You want to add a GPU for the weekend. |
| `voter` | No | Yes | A trusted machine can keep decisions moving without a GPU. |
| `entry` | No | No | Your laptop needs a client identity or a route to the voters. |

Set up the workstation as `compute` and invite the rental as a
`worker`. The network now has two places to run a job and exactly
one vote. When the rental goes offline, all the votes are still
available. The workstation can dispatch jobs that fit at home.

There is a cost to giving the workstation the only vote. If **it**
goes offline, even a perfectly healthy worker can't get permission
to start the next job.

### What can the laptop do?

Your laptop can relay API requests as an `entry`. Starting with
`v0.1.0-alpha.2`, it can also [supply a dataset](/gdac/book/packages-and-replicas/#can-you-close-the-laptop)
to the workstation or keep a copy you send to it. Neither use
gives it a vote or a job. Its administrators can read the files
you put there.

On a development build, you can [check storage](/gdac/reference/commands/#check-node-storage)
and set a limit for any of the four roles. Setting a limit on an Entry
leaves its execution and voting rights unchanged.

### What changes when you add a voter?

The voters elect a leader and require a **majority** to approve new
commands. Count the current voting members, including the offline ones.
Take half, round down and add one. Workers and entries never enter
this calculation. A new voting member only counts once promoted.

| Voters | Votes needed | How many can be offline? |
| ---: | ---: | ---: |
| 1 | 1 | 0 |
| 2 | 2 | 0 |
| 3 | 2 | 1 |
| 4 | 3 | 1 |
| 5 | 3 | 2 |

Suppose the workstation is a `compute` and you have two trusted
`voter` machines. All three can reach the worker. If the workstation
goes down, the other two have enough votes to take over. They can
send work to the rental. They can't run it themselves.

Give a machine a vote only if you trust its administrators with the
entire network. Voting hosts hold credentials for the shared control
store. Workers still need your trust with the files and commands sent
to them and with the results they report.

## Who can use the client?

You might want to check the queue from your laptop without letting
someone who borrows it start a job. Or you might want to administer
the network from the laptop while it has no vote at all.

A device's **client access** is independent of its service role.
An invitation defaults to `entry` with `none`. Each level below
adds permissions to the previous one.

| Access | What the device's client can do |
| --- | --- |
| `none` | No ordinary requests. A worker with this level can still execute assigned jobs. |
| `viewer` | Inspect jobs, plans, nodes, membership and the package catalog. Open the dashboard. |
| `operator` | Submit and control jobs, read logs and outputs, manage packages and change compute settings. |
| `admin` | Invite or remove devices and change their access. |

Suppose the laptop has `none` access. An Operator on the workstation
can still request a transfer from it. The voter checks the Operator's
credentials, and the laptop's daemon serves the authorized copy. The
person at the laptop still can't use its client to request a transfer.

Operators share authority over jobs. Use a network where they trust
one another. Viewers can read descriptions and scheduling information.
Keep secrets out of those fields.

An Admin can change access while the daemon keeps its role. Run
`gdac network list` to check the current assignment. To change the
role itself you'll need to retire the device and enroll a new ID.

## Is the machine available?

Suppose you've accepted the invitation. You can see the rental in
the network list, yet your evaluation won't start. There are four
different things to check, in order.

| Question | Where to look |
| --- | --- |
| Does the device belong here? | `gdac network list` shows membership, including invitations. An `active` member can be offline. |
| Has it reported recently? | `gdac nodes` shows `online` after a fresh heartbeat. An `unconfirmed` registration needs fresh evidence. An `offline` member has no current registration. |
| Can GDAC use its resources? | Check **Resources** for a compute node or worker. An online node with driver trouble can be `unavailable`. |
| Can this job run there now? | A `ready` machine can still be busy. Inspect `gdac job JOB_ID` and `gdac plan --live`. |

These questions also explain why the fleet total can drop after a
leader change. Wait for fresh reports before counting cards. GDAC
counts ready capacity separately from membership.

### Choosing where to ask

On a client that knows `desk` as an API endpoint, you can run

```sh
gdac --via desk jobs --node lab
```

The client asks `desk` for jobs whose latest attempt was on `lab`.
You may be able to inspect that history even when you can't reach
`lab` to fetch a result. An entry can relay requests to a voter.
Logs and output downloads still need a route to the execution node.

## What happens to work already underway?

Losing a vote can't undo a command. A running trainer may continue,
and a node that already received a valid start grant can use it once
while disconnected. A later `finalize` command needs its own approval.

If GDAC can't establish what happened to an attempt, the job can show
`unknown`. Its claim stays in place. Starting a replacement could
leave two trainers writing to the same destination.

Restore connectivity and restart a stopped daemon manually with
`gdac start` on the original machine, using its existing deployment
directory. Give GDAC time to reconcile the reports. If the leader
failed, a surviving majority can elect its replacement automatically.
That election doesn't restart the failed daemon.

On Monday, collect the results before returning the rental. Finish
its jobs and transfers, preserve any packages you need and retire the
worker while it's reachable. Treat permanently losing a machine as a
separate decision. The [membership commands](/gdac/reference/commands/#manage-membership)
explain what giving up reconciliation can cost.

To try Friday's setup without renting anything, [add a second node
on loopback](/gdac/guides/add-a-worker/).
