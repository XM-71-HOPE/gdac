---
title: Trust and Access
description: Choose what a machine can do for the network, what someone using its client can do and whose work you need to trust.
---

Try `gdac jobs` on the workstation and you can see the job running on
the rental. Try it on the rental itself and you may get a permission
error. The machine trusted to run your code can't even ask what's in
the queue.

When you invited `lab` as a Worker, you gave its daemon permission to
pick up work assigned to `lab`. You left the client at its default
access level, `none`. GDAC issues separate credentials for those two
purposes. You can give a laptop permission to manage the entire queue
without letting it run a single job.

## A laptop at the library

You'd like to see whether training finished while you're away from
your desk. The laptop needs a client that can read the queue. It has
no reason to vote on decisions or run training.

From an Admin client, issue an invitation for `book`.

```sh
gdac network invite --id book --role entry --access viewer
```

Follow the [same enrollment procedure](/gdac/book/nodes-and-networks/#invite-one-worker)
as for `lab`, using `book.invite` and the laptop's own address. Once
enrolled, you can open `gdac tui` on the laptop. You can see that a
job failed and inspect its status. To read its logs, you'll need more
access.

Each access level includes the permissions above it.

| Client access | What it adds |
| --- | --- |
| `none` | The device has a client identity but can't make ordinary requests. |
| `viewer` | Inspect jobs, plans, members, nodes and the package catalog. Open the dashboard. |
| `operator` | Read logs and outputs, submit and control jobs, manage packages and edit compute settings. |
| `admin` | Invite or remove devices and change client access. |

The first device in a new network starts with Admin access. To give
the laptop permission to manage jobs, run these commands as an Admin.

```sh
gdac network access book operator
gdac network list
```

The laptop now has the same authority over jobs as every other
Operator, including jobs submitted from other machines. The network
checks the client's current level on each request. You don't need to
issue another invitation or move the workstation's credentials.

To go back to observation, set the level to `viewer`. To withdraw
ordinary client access altogether, set it to `none`. Either way,
`book` stays an Entry. Changing its service role would require retiring
the old identity and enrolling a new one.

### What a Viewer can learn

Descriptions can be useful to everyone watching a shared queue. A
description like “Reproduce the baseline with the corrected split”
explains why you're running the same experiment again. It may also
tell someone who can see the queue more than you intended. GDAC hides
job scripts and link paths from Viewers, but they can see descriptions
and scheduling information. Keep private values out of those fields.

The same distinction helps when you give an [AI agent](/gdac/automation/agents/)
a task. A Viewer can investigate why a job is waiting. Collecting its
outputs requires an Operator. If the agent uses your existing client,
it can make the same requests you can. A request to look at one job
doesn't limit the client's permissions to that job.

Now consider the administrator of the rental. They can [check the local
runtime](/gdac/guides/runtime-setup/) on a Beta 1 worker even when its
client has no access to the queue. Your Admin client on the workstation
can invite that worker, but it can't choose Unix accounts on the rental
or authorize a GPU for those accounts. Both decisions belong to the
administrator of the machine.

## Who asked for the copy?

Suppose `book` has the only copy of a dataset. You withdraw its
client access but leave the daemon running. From `desk`, you request
a transfer of that dataset to `lab`.

On Alpha 2 and later, that transfer can still work. There are three
distinct roles in this one operation.

1. The Operator on `desk` asks for the copy. A voting host checks the
   Operator's credentials and authority.
2. The Entry on `book` supplies files for an authorized transfer. Its
   local client couldn't have requested the transfer itself.
3. The Worker on `lab` stores the copy. Its administrators can now
   read those files.

If a client uses `--via book` to relay a request, the voting side
still checks the original client. Passing through the laptop doesn't
give the caller the laptop's access level.

That leaves a practical limit on what permissions can do for you.
Taking away the laptop's client access doesn't take back the copy on
the rental. And giving a Worker `none` doesn't keep the owner of the
machine from looking at files you send it.

## Who produced the files?

When you register a new package version on a remote Worker, the
Worker can report what it found. Before you accept that report, you
need a reason to believe these are the files you meant to register.
For a new version, remote `import` and `link` on a Worker or Entry
require confirmation of the manifest or an independently known
`--expected-digest`. Copying the value out of the same unverified
report adds no evidence.

The [tokenizer](/gdac/book/from-preprocessing-to-training/) has a
different problem. You submit the job before the tokens exist. If
you already knew the correct digest, you probably wouldn't need to
run the tokenizer in the first place.

When you declare a publication, you choose the job, the directory
under `outputs/` and the exact package version in advance. You trust
the machine that runs the command to supply the first valid manifest
for that target. The voting side records the digest. A later copy
has to match it, even if someone asks a different machine to send it.

Two tokenizers can produce different, perfectly well-formed files.
If using the wrong vocabulary would invalidate a week of training,
check the vocabulary in the producing job before it succeeds, and
run it on a host you trust with that check. You can also inspect the
result before [publishing it by hand](/gdac/book/from-preprocessing-to-training/#what-if-publication-fails).

## Who can admit another machine?

A Worker can report the wrong result for work assigned to it.
A voting host has access to the network's shared control store. Its
administrators have authority over much more than the jobs sent to
that host. This is why inviting a `compute` or a `voter` asks you
to confirm that you trust the machine. Limiting its client to `none`
leaves that trust in place.

Admitting a new device involves three decisions that often happen
on the same workstation.

- **An Admin** chooses the identity, service role and client access.
  Any Admin has this power, including one using an Entry.
- **A voting majority** records the membership change. A newly
  admitted voting host joins as a learner and counts only after
  promotion.
- **The signing host** issues credentials. It needs the network's
  signing keys and must be available through redemption.

The first deployment normally has all three. Adding two trusted
voters can let scheduling survive a workstation outage. If the
workstation holds the only signing keys, new machines still have to
wait for it to come back.

An invitation normally lasts 30 minutes. Keep the file private until
it's redeemed. If the client lost the reply while saving an invitation,
retry from the same client directory with the same options before
expiry. Keep its pending file and use a fresh output path if needed.
An Admin can withdraw an unused invitation with `gdac network remove`
and the invited ID. Demoting or removing an Admin also cancels that
Admin's unclaimed invitations.

## Retiring a device

At the end of the weekend, `gdac network remove lab` retires the
member. It leaves the machine's data and certificates on disk.
There are separate steps for retiring a device, revoking its
certificates and disposing of the files it held.

Certificate revocation requires the current signing authority.
The local `gdac network revoke` operation updates revocation lists.
Distribute the updated lists to the remaining nodes and clients and
restart the daemons to close existing connections. The operator guide
in the source checkout, `OPERATIONS.md`, gives the file locations
under **Signing authority and revocation**. Running the command alone
doesn't update every machine.

This distinction matters most if you lose a device unexpectedly.
Revoking credentials cannot recall files a machine already received
or stop a command it was authorized to run. To decide what to do
about unfinished work, you need to know [what the network can still
establish](/gdac/book/availability-and-recovery/).
