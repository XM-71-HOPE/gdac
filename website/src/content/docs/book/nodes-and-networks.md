---
title: Nodes and Networks
description: Add a GPU for the weekend, follow a job to the machine that runs it and take your files home again.
---

On Friday you rent a machine with a larger GPU. It should take the
jobs that don't fit on your workstation. You'd like to keep submitting
them from the same terminal, and you'd like the queue at home to carry
on as usual when you give the machine back on Monday.

The second part is easy to overlook. Suppose both machines had to
agree before starting a job. Returning the rental without first
changing that arrangement would leave your workstation waiting for
a vote from a machine you no longer have.

You can settle this on Friday by choosing how the new machine joins
your **network**, the group of machines that share a GDAC queue.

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

For this weekend, call the workstation `desk` and the worker `lab`.
Here is how the two machines share the work of running one job.

1. You submit a job to the network. It goes into the same queue as
   everything else you submitted this week.
2. Only `lab` has a card large enough. Once the inputs and environment
   are ready, the voting side can authorize a start on `lab`.
3. The daemon on `lab` receives the authorization and runs the command.
   The output files stay on `lab`. You can read the job's status through
   `desk` and collect the files before you return the machine.

Adding the worker gives jobs a new place to run. A job that requests
two cards still needs to find both on **one** node. The scheduler
can't pair the card in `desk` with the one in `lab`.

### What can the laptop do?

A laptop can join as an `entry`. It can relay client requests when
you can't reach a voter directly. Starting with Alpha 2, it can also
[supply a dataset](/gdac/book/packages-and-replicas/#can-you-close-the-laptop)
or receive a copy for you to take home. In Alpha 3 you can
[set a storage limit](/gdac/reference/commands/#check-node-storage)
on any of the four roles.

You can administer the network from an Entry or give its client no
access at all. We'll look at [that choice](/gdac/book/trust-and-access/)
in the next chapter.

## One network, two addresses

If you ran [Your First Job](/gdac/your-first-job/), you already used a
network with one member. It listened on `127.0.0.1`. From the rental
that address refers to the rental itself. To use two physical machines,
both have to advertise addresses the other can reach.

You may already have an SSH prompt on the rental. Try looking at the
connection from the other end. Can the rental reach the workstation's
GDAC port? Can your client reach the worker to read a log? A provider
can forward SSH to a container without giving you either of those paths.
Check both before you claim an invitation.

For a **new** network, you can give the first node a stable hostname
when you create it. In the examples, replace `desk.lab.example` and
`worker.lab.example` with names that resolve on your private network.
Use matching GDAC releases. The commands below use real devices.
To try the whole process with simulated GPUs on one machine, follow
[Add a worker](/gdac/guides/add-a-worker/) instead.

On the workstation, in a fresh deployment, run

```sh
gdac init --id desk --my-host desk.lab.example
gdac start
gdac nodes
```

If you already have a reachable network, keep it and skip initialization.
A machine registered with a loopback address stays registered with that
address. GDAC currently has no command to change it. Choose the name
before you start submitting work.

The node ID `desk` is how you refer to the machine in a job. Its
hostname is how other machines connect to it. When the IP behind a
registered name changes, update name resolution and restart the affected
daemon. Other members look up the name on new connections.

### Invite one worker

The worker can pick up jobs as soon as it's ready. Check the queue first.
If a job allows automatic transfers, bringing a new machine online can
start a dataset transfer before you've submitted anything new.

From an Admin client on the existing network, create an invitation.

```sh
gdac network invite --id lab --role worker
```

This writes `lab.invite` in the current directory. Whoever redeems
it first gets that identity. Send just this file over a trusted channel.
Keep `desk` running during enrollment. In this network it holds both
the only vote and the keys that sign new certificates.

On the rental, in an empty deployment directory, join the existing
network and start the daemon.

```sh
gdac network join lab.invite --my-host worker.lab.example
gdac start
```

A plain `gdac init` here would create a second network with an empty
queue. If joining is interrupted, retry with the same deployment and
invitation before it expires. Remove the private invitation once the
new member has joined.

## Is the machine available?

Back on `desk`, you can now see `lab` in two reports.

```sh
gdac network list
gdac nodes
```

The first report can still list a machine you turned off yesterday.
The second tells you whether GDAC has heard from it recently and
what it can offer. For a particular job, check one step further.

| Question | Where to look |
| --- | --- |
| Does the device belong here? | `gdac network list` shows membership, including invitations. An `active` member can be offline. |
| Has it reported recently? | `gdac nodes` shows `online` after a fresh heartbeat. An `unconfirmed` registration needs fresh evidence. An `offline` member has no current registration. |
| Can GDAC use its resources? | Check **Resources** for a compute node or worker. An online node with driver trouble can be `unavailable`. |
| Can this job run there now? | A `ready` machine can still be busy. Inspect `gdac job JOB_ID` and `gdac plan --live`. |

These questions also explain why the fleet total can drop after a
leader change. Wait for fresh reports before counting cards. GDAC
counts ready capacity separately from membership.

Suppose `lab` is online and ready, but you submitted a job that
requires `datasets/project-a@1.3.0`. If only `desk` has the dataset, both
nodes can be ready and neither can run the job. Check the per-node
reasons with `gdac check train.toml --details` before submitting, or
inspect the job you already queued. The [package transfer](/gdac/book/working-with-packages/#send-a-copy-to-another-node)
you learned earlier now has a destination.

## Choosing where to ask

Three different machines can take part when you look up a result.
You might be typing on a laptop, asking `desk` about a command that
ran on `lab`.

```sh
gdac --via desk jobs -a --node lab
```

`--via desk` selects a known API endpoint. `--node lab` filters the
jobs by their latest attempt. Neither option moves a job. The `-a`
includes closed jobs, so the evaluation is still there after it finishes.

If you've enrolled your laptop as `book`, other clients can use it as
a relay. Refresh their saved endpoints with `gdac network list` while
a voter is reachable. Later, `gdac --via book status` can reach that
voter through the laptop. The laptop needs its own route to the voter.

You can get a perfectly good status report this way and still be
unable to read a log. A status report comes from the network's records.
Logs and output downloads require the client to reach the execution
node. A package transfer needs a route between the storage hosts.
The default API and transfer port is TCP 9870. The two control ports,
9871 and 9872, are for voting hosts.

## Before you give the machine back

On Monday, check `gdac jobs -a --node lab` again. A paused trainer can
still depend on its original environment on `lab`. Finish outstanding
work and transfers, collect the outputs you want to keep and check
that you have another copy of any packages you need.

An Admin can then run `gdac network remove lab`. You can also run
`gdac network leave` on the worker while it's still available. Keep a
majority online until `gdac network list` shows `removed`. The old ID
stays reserved. Choose a new ID next weekend.

Retiring the member leaves its files on disk. Account for any data
you put there before you return the machine. Withdrawing trust in its
[certificates](/gdac/book/trust-and-access/#retiring-a-device) is a
separate operation.
