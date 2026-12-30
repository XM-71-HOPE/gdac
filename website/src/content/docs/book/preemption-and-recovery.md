---
title: Preemption and Recovery
description: Derive the memory GDAC commits to returning jobs, see who can delay a recovery and check the rules with the offline planner.
tableOfContents:
  maxHeadingLevel: 2
---

A minute of image generation can cost you an afternoon of training,
even when the trainer saves a perfect checkpoint.

Consider a shared 16 GiB GPU. Your training run, A, needs 12 GiB.
You give a short image generation job, B, permission and enough
priority to interrupt it. B needs 8 GiB. Once A has saved its
checkpoint and stopped, B starts. The card now has 8 GiB free.

That looks like a good time to start an 8 GiB inference server.
A minute later the images are ready. The server is still running,
leaving 8 GiB free. Training needs 12. Putting A first in the queue
won't help as long as the server stays up.

GDAC accounts for A's return **when it decides whether to start
the server**.

## How much can the server use?

Assume the card can be shared, there's plenty of host memory and the
server will stay up. Call its GPU memory request *x*, in GiB. There are
two points at which the server has to fit.

| When | Who needs the card | Condition |
| --- | --- | --- |
| Now | B and the server | 8 + *x* ≤ 16 |
| After B finishes | A and the server | 12 + *x* ≤ 16 |

The tighter limit wins. You can give the server **4 GiB** without
delaying A. Giving it more would be a second decision to let another
job go ahead of A. We'll see when GDAC permits that.

When GDAC interrupts A to make room for B, it **preempts** A. The
running [attempt](/gdac/book/thinking-in-gdac/#follow-the-job-across-attempts)
ends. What survives is A's **allocation**, its claim on host memory
and on specific GPUs on this node. When A resumes, a new attempt
uses that same allocation.

The two allocations record the full amounts, 12 GiB and 8 GiB.
The jobs take turns, so the scheduler needs room for the larger
request. Their **peak commitment** is 12 GiB. If B had needed
14 GiB, the peak would be 14 GiB, leaving the server just 2 GiB.

This is also why a manual pause behaves differently. If you pause A
yourself, GDAC gives up its allocation once the pause and release
succeed. The server can take all 8 GiB alongside B. When you ask to
resume A, it has to obtain capacity again.

## Who waits for whom?

Suppose B is the 14 GiB job. Now a third job, C, needs 4 GiB and
preempts B. We'll draw an arrow from the job that waits to the job it
waits for. Read each arrow as “waits for.”

![A (12 GiB) waits for B (14 GiB), which waits for C (4 GiB).](../../../assets/preemption/wait-chain.svg)

C is running. A would fit beside it exactly. Why keep A waiting?

Consider what happens as soon as C finishes. B should be able to
return, but A and B need 26 GiB together. Starting A now would mean
either delaying B or interrupting A a second time. If C runs for
ten seconds, A might spend most of that time loading a checkpoint
only to have to write it out again.

GDAC preserves the order of return. While that order holds, C goes
first, then B, then A. Even with backfilling enabled, a free stretch
of GPU time doesn't by itself let A skip B. GDAC can let A return
early if it can still honor the other claims. It can also consider
a fresh preemption if the jobs' policies and priorities allow one.

A chain of arrows also counts as a wait. A waits for C through B.
If C had lower priority than A, the fact that it outranked B alone
wouldn't give it permission to delay A. GDAC rejects a chain that
loops back to its starting point, since nobody in that loop could
go first.

The arrows describe who can return to the card. A
[dependency](/gdac/book/dependencies/) written in a job file, such
as a requirement that another job succeed, has its own lifetime.
Finishing a handoff can't satisfy a success requirement.

## The busiest moment may still be ahead

Go back to the 16 GiB card. This time B and C each need 8 GiB.
First B preempts A. C then takes the other 8 GiB, with permission to
delay A as well. Finally D needs 14 GiB and preempts both B and C.

![A (12 GiB) waits for B and C (8 GiB each). Both wait for D (14 GiB).](../../../assets/preemption/wait-diamond.svg)

The four requests add up to 42 GiB. D is the only job running, so
we might see just 14 GiB in use. To find the commitment, follow the
jobs back onto the card.

| What has finished | Jobs that can run together | GPU memory |
| --- | --- | ---: |
| Nothing yet | D | 14 GiB |
| D | B and C | 16 GiB |
| D and one of B or C | The other one | 8 GiB |
| D, B and C | A | 12 GiB |

The busiest moment comes just after D finishes. Even a 1 GiB server
would need permission to delay somebody. Looking at D alone misses
this. Following a single chain of arrows misses it too.

For a small plan you can find the peak by hand. Pick a group of
jobs that could be active together. If an arrow, or a chain of
arrows, leads from one member to another, they have to take turns
and can't both belong to the group. Add up the requests in each
possible group and take the largest sum.

## Will the whole job fit?

Work out that largest sum separately for host RAM and for the
VRAM on each card. A job using several cards returns on the whole
set. Count its host RAM once and charge each GPU for its own share.

The heaviest group can differ from one resource to another. If D
needs 32 GiB of host memory, A needs 24 GiB and B and C need just
8 GiB each, D alone sets the RAM peak. B and C still set the GPU
peak at 16 GiB. Both limits have to hold.

In **Alpha 3** GDAC also counts CPU-only job slots. Each CPU-only
job occupies one slot. A GPU job occupies none. Interrupting a GPU
trainer might free some host RAM for a CPU-only tokenizer, but it
can't free a CPU-only slot.

[Appendix A](/gdac/book/the-mathematics-of-preemption/) proves that
the group calculation covers every possible order of return and
shows how GDAC finds the peak without listing all the groups.

So far we've assumed that memory use matches the request. The planner
also takes measurements into account when it has them.

- Charge each allocation the larger of its request and the usage
  attributed to its current attempt, for each resource. For a GPU it
  neither requests nor uses, the charge is zero. Once an attempt has
  stopped and released its memory, its allocation still carries the
  full request.
- Start with the node's budget after its safety margin. Subtract usage
  outside the allocations. To find that usage, subtract the attributed
  measurements from the observed total, stopping at zero. This keeps
  the same bytes from being charged twice.

For example, suppose a 16 GiB card reports 11 GiB in use, including
9 GiB attributed to a job that requested 8 GiB. That leaves 2 GiB
of outside use. The planner has a 14 GiB budget, charges the job
9 GiB and has 5 GiB left if this is the only allocation. A program can
still grow beyond its request after the measurement.

Memory is only half the test. Every pair that could run together must also be
allowed to share. A node with concurrency disabled, or a job with
`exclusive = "node"`, rules out any other job running alongside it on
that node. With `exclusive = "gpu"`, the conflict arises when the two
allocations have a card in common. Checking pairs suffices because a
sharing conflict always has two participants.

## When can a wait go away?

An arrow records a constraint on the next decision. Sometimes that
constraint outlives the job that caused it. Sometimes we can lift it
while the job is still running.

### A job leaves the middle of a chain

In the chain A → B → C, you manually pause B while it's waiting.
Once B's allocation can be released, A still has to wait for C.
GDAC replaces the two arrows through B with A → C.

To see why, give C 8 GiB in place of the original 4 GiB. Erasing
both arrows would let A and C return together, committing 20 GiB
on a 16 GiB card. Removing a job would suddenly leave the card
overcommitted.

The same rule works with several jobs on either side of B. Each
job waiting directly for B inherits the jobs B was waiting for.
The scheduler can then test whether any of those waits can be
lifted safely.

### A job can come back early

Try a different arrangement. A needs 12 GiB, B needs 11 GiB and
C needs 1 GiB. With no other work, C can use 1 GiB of the 4 GiB
left over when A returns. There's no reason for A to wait for C.

Suppose instead that D already holds those 4 GiB when B and C arrive.
Both B and C have permission to go ahead of A.

![A (12 GiB) waits for B (11 GiB) and C (1 GiB). D (4 GiB) is independent.](../../../assets/preemption/wait-fork.svg)

B finishes first. Can A come back? Try removing A's remaining arrow
to C. That would allow A, C and D to run together. They need
12 + 1 + 4 = 17 GiB, so the arrow stays.

Now D finishes. Try again. A and C together need only 13 GiB.
**A can resume while C is still running.** C doesn't have to exit
to give back the exact memory it once borrowed. GDAC never
had to assign an owner to that gigabyte.

This is the test for a recovery that asks nobody else to yield.
Clear all of the returning job's outgoing arrows in a trial graph,
keep its incoming arrows and check the whole graph again. Leaving
even one outgoing arrow would still keep the job waiting. Removing
arrows can let more jobs run together, so GDAC recomputes the peaks
and checks sharing again.

## Who can make a job wait longer?

A job can delay a recovery without interrupting a single process.
Go back to the 12 GiB training job and the 8 GiB image generation
job. A 5 GiB server fits alongside the image job today. It would
also leave training 1 GiB short tomorrow. Starting it requires
permission to add a wait from training to the server.

That permission has two sides. In a job file, the two switches go
at the top, before any TOML table.

| Setting | Effect |
| --- | --- |
| `can_preempt = false` | This job cannot make another job yield to it. |
| `preemptible = false` | Other jobs cannot impose a new wait on this job. |

Both switches default to true in a job file. To be able to yield, a
job also needs **both** `interrupt` and `resume` under `[commands]`.
Your scripts decide how to save and load progress. A job with only
`start` can still preempt others. Think carefully before allowing
a long-lived server to do that. A claim protects a job's place, but
there's no deadline by which the server has to finish.

### Check every new delay

For each job, compare everyone it waits for before and after the
proposed change, following the arrows as far as they go. For each
new pair, three conditions must hold.

1. The job going ahead has permission to preempt.
2. The job being delayed can yield. An unresolved claim, such as one
   held while GDAC checks whether a process has stopped, cannot yield.
3. The job going ahead has **strictly higher** current priority than
   the job being delayed.

A running process may be the only one that needs to stop. Several
jobs can acquire a new wait as a result.

Suppose A is waiting for B. You raise A's priority to 5. B has
priority 2. A is set to `can_preempt = false`, so B keeps running.
Now C wants to preempt B.

| Job | Waits before | Waits after | Newly waits for |
| --- | --- | --- | --- |
| A | B | B, C | C |
| B | None | C | C |

Only B needs an interrupt. C still needs to outrank **both** A
and B. At priority 5 it ties A, so the proposed handoff fails.
At 6 it passes the priority test. Drawing just one more arrow has
affected two jobs.

Changing a priority doesn't rewrite old waits. If A is allowed to
preempt, the planner can try a reversal. It first clears A's outgoing
arrows in the trial graph, then considers making B wait for A. This
avoids a cycle and puts the reversal through the same tests as any
other preemption.

## How GDAC chooses a handoff

Imagine you want to run a 12 GiB job. One card has 4 GiB free.
The two jobs there use 2 GiB and 10 GiB. Stopping both would work.
Stopping just the 10 GiB job would also work. A second card might
even have room for you already.

The planner considers the complete set of GPUs a job needs on one
node at a time. It tries to fit the job without adding any waits.
Where that fails, it can try sets of allocations that would yield.
It can skip a redundant target. If X already waits for Y, making Y wait for the new job
also makes X wait for it. Adding a second arrow from X buys nothing.

The [placement order](/gdac/book/resources-and-placement/#placement-order)
applies across all the eligible nodes. Here's what it means for this
handoff.

1. Prefer a placement that adds no waits, even over a preferred
   machine that would require preemption.
2. Minimize the highest priority among jobs acquiring new waits,
   including indirect ones.
3. Interrupt as few running attempts as possible. In the example,
   if the 10 GiB job has the higher priority of the two, either
   choice affects it. Stopping it alone wins.
4. Prefer a better match to the user's preferences, then less
   unused GPU memory summed over the selected cards. Break remaining
   ties by node ID, ordered GPU IDs, then the number and ordered IDs
   of newly delayed jobs.

This comparison is made for one job at a time. On each node, GDAC
first considers recoveries on their original devices. It then works
through the queue. Within each pass, higher priority comes first,
then earlier queue position, then job ID. A queued job can still
delay a proposed recovery if it passes the new-wait test. In that
case there's no reason to resume a process just to interrupt it.

A node's backfill setting determines whether later queued jobs can
use resources protected for an earlier waiting request. It never
waives the tests on allocations already in the graph.

### From a plan to a running job

`gdac plan --live` shows a proposal. It can't interrupt a process
or authorize a start. For an actual handoff, GDAC needs authorization
from a majority of voting members. It must also verify that the
interrupt command succeeded, that the old attempt stopped and that
its resources are available before handing them over. A checkpoint
file appearing on disk alone establishes none of those facts.

In Alpha 2, a [long checkpoint](/gdac/book/job-lifecycle/#how-long-can-a-checkpoint-take)
can delay work on another GPU. During an automatic handoff GDAC
holds new dispatches on that node, even for an idle card. Look for
`handoff in progress` in the waiting job's report. A manual pause
on its own leaves the other card available under the usual placement
rules.

In **Alpha 3**, another card can take independent work
during that checkpoint. Suppose a trainer needs 24 GiB of RAM, its
replacement needs 48 GiB and the host has 64 GiB. A job on the other
card that needs 16 GiB fits alongside either one. A job that needs
32 GiB fits today but would block the replacement, so it waits.
GDAC also checks the GPU sets, CPU-only slots, queue protections,
sharing, exclusivity and recovery commitments before admitting work.

Once the handoff succeeds, you can follow the original training
job with `gdac job ID`. Its next attempt runs your resume command
with access to the same `outputs/` directory.

### Reading a recovery decision

Start with the job that gave way. In `gdac --json plan --live`,
the entry for its ID under `nodes.NODE.target` describes its place
in the proposed plan. Follow `waits_for` to see who would have to
finish first. Compare `peak` with the node's budgets to see what
GDAC has left to offer. [Diagnose a wait](/gdac/guides/diagnose-a-wait/)
walks through the fields.

A recovery claim protects capacity. The job ahead can run for an
arbitrary length of time, and an authorized higher-priority request
can add another wait. If a particular experiment must run to
completion once it starts, set `preemptible = false` before the
handoff.

## Try the model on two snapshots

Run these exercises in the extracted release or source directory with
the [CLI on your path](/gdac/installation/). **No daemon or GPU required.**
Each plan reads an example file and prints a decision. No jobs run and no
devices are reserved. The `sed` commands change the input for one run and
leave the files intact.

### How much room is left?

The GPU has 16 GiB. Sharing is enabled, host memory is plentiful and the
job that interrupted training has finished. The example calls the
third job `render`. Higher numbers mean higher priority.

| Job | Priority | GPU memory | Situation |
| --- | ---: | ---: | --- |
| Training | 1 | 12 GiB | Ready to resume |
| Inference | 10 | 4 GiB | First in the queue, cannot interrupt other jobs |
| Render | 5 | 16 GiB | Allowed to interrupt lower-priority jobs |

Look at `examples/recovery.json` if you want to see the allocations. In an
offline snapshot, `can_yield` and `can_preempt` record permissions the
planner receives explicitly. An omitted permission is false.

```sh
gdac plan examples/recovery.json
```

Look for these two lines in the plan.

```text
Start inference on home [gpu-0]
Resume training on home [gpu-0]
```

These two lines describe one plan. Inference takes the spare 4 GiB, so
training can resume alongside it with 12 GiB. Render would need the whole
GPU, including the 4 GiB assigned to higher-priority inference. It waits.

The reason for render can mention **32 GiB**. The planner tried to
add a 16 GiB render to a plan that already accounted for 16 GiB. Render's
own request is still 16 GiB.

#### Change one number

Keep the priorities fixed and give inference 5 GiB instead.

```sh
sed 's/"vram": "4 GiB"/"vram": "5 GiB"/' examples/recovery.json | gdac plan -
```

Only training resumes. Together the two jobs would need 17 GiB. Inference
has priority 10, but it cannot initiate preemption. This node also has
strict queueing enabled, so render cannot skip the waiting inference job
on the same GPU.

A memory monitor could show the same 16 GiB free in both snapshots.
The extra 1 GiB in the second request is enough to change which jobs
can run when training comes back.

### Who else would have to wait?

Try a different 16 GiB machine. Training gave way to inference. While it
was waiting, its owner raised its priority to 5. The existing handoff
remains in place. A render job now arrives.

| Job | Priority now | GPU memory | Situation |
| --- | ---: | ---: | --- |
| Training | 5 | 14 GiB | Waiting for inference |
| Inference | 2 | 4 GiB | Running |
| Render | 6 | 13 GiB | Asking to interrupt inference |

Both existing jobs allow preemption. Inference and render need 17 GiB
together. The render can start only by interrupting inference.

```sh
gdac plan examples/nested.json
```

Look for `Interrupt inference` and `Start render`. Render has higher
priority than both the job it interrupts and the training job it delays
indirectly.

With no further changes, render runs first, then inference resumes, then
training resumes. Only one of the three runs at a time. The largest request
is 14 GiB, which is why the plan reports a peak commitment of 14 GiB.

#### Lower the render priority to 5

Render still outranks inference but now ties training.

```sh
sed 's/"priority": 6/"priority": 5/' examples/nested.json | gdac plan -
```

This time there is no interruption. Inference keeps running. Letting
render go first would give training one more job to wait for, and render
now **ties** training. GDAC requires strictly higher priority than every
job that would acquire a new wait, even a job that has already stopped.

If you see **27 GiB** in the waiting reason, add training's 14 GiB to
render's 13 GiB. The planner has to leave room for training to return
when inference finishes. Render cannot make training wait any longer.

The [mathematical appendix](/gdac/book/the-mathematics-of-preemption/)
explains how these checks work for any number of allocations. The
next chapter follows another reason the scheduler can leave a GPU
idle, [a missing package version](/gdac/book/packages-and-replicas/).
