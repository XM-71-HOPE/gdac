---
title: Preemption and Recovery
description: Derive the memory GDAC commits to returning jobs, see who can delay a recovery and check the rules with the offline planner.
tableOfContents:
  maxHeadingLevel: 2
---

A training job, A, uses 12 GiB on a 16 GiB card. You submit B to
generate a few images. B needs 8 GiB, so the two jobs can't run
together. A saves a checkpoint and stops. B starts.

There's now room for another 8 GiB on the card. It seems like a good
time to start an inference server.

Suppose you do. A minute later B finishes. You have 8 GiB free and a
training job that needs 12. You could put A at the very front of the
queue and it would still be there tomorrow morning.

**If you want A to resume when B finishes, you have to make that
decision while B is still running.**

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

A keeps a claim for the full 12 GiB. B gets a claim for the full
8 GiB. How much memory do those two allocations commit between them?
Since A and B take turns, we need the larger of their two requests,
12 GiB. If B had needed 14 GiB, the answer would have been 14 GiB,
leaving the server just 2 GiB.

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

### The wait graph

For each node, put one vertex in a graph *G* for each allocation.
Keep a multi-GPU job in one piece. It needs all its cards together.
Draw the direct waits as edges. A cycle would leave every job on
the cycle waiting for another member, so GDAC rejects cycles.

Write *u* ≺ *v* if you can follow one or more arrows from *u* to *v*.
In the drawing, A ≺ C even though there's no arrow directly from A
to C. This relation includes all the indirect waits. It's a **strict
partial order**. A job never waits for itself, waits carry through a
chain, and two jobs can be unrelated.

A vertex with no outgoing arrows is called a **sink**. It has nobody
left to wait for in this graph. There can still be other reasons it
can't start, such as a pending check on its previous attempt.

These arrows describe the order in which allocations can return on
this node. A dependency you wrote into a job, such as a requirement
that another job succeed, has its own lifetime. Preemption never
turns that dependency into a wait for GPU memory.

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

### Finding the groups that can run together

Two jobs can be in the same group only if neither can reach the
other by following arrows. We call such a pair *incomparable*.
A set of pairwise incomparable vertices is an **antichain**.
Here {B, C} is an antichain. So are {A} and {D}. The pair {A, D}
fails the test because A reaches D through B and through C.

For one resource *r*, let *w*<sub>r</sub>(*v*) be the amount charged
to allocation *v*. Write 𝒜(*G*) for the collection of all antichains.
The **peak commitment** is the weight of the heaviest one.

<math display="block" aria-label="R sub r of G equals the maximum over antichains S of the sum of the weights in S."><msub><mi>R</mi><mi>r</mi></msub><mo stretchy="false">(</mo><mi>G</mi><mo stretchy="false">)</mo><mo>=</mo><munder><mo>max</mo><mrow><mi>S</mi><mo>∈</mo><mi>𝒜</mi><mo stretchy="false">(</mo><mi>G</mi><mo stretchy="false">)</mo></mrow></munder><munder><mo>∑</mo><mrow><mi>v</mi><mo>∈</mo><mi>S</mi></mrow></munder><msub><mi>w</mi><mi>r</mi></msub><mo stretchy="false">(</mo><mi>v</mi><mo stretchy="false">)</mo></math>

This is the **maximum-weight antichain** problem. With no allocations,
the empty set gives a peak of zero. A single heavy job can outweigh
many small ones. For instance, give D a host memory request of 32 GiB,
A a request of 24 GiB and B and C just 8 GiB each. The peak for host
memory occurs when D runs. The peak for GPU memory still occurs when
B and C run together.

Development builds also apply this calculation to CPU-only slots.
Give each CPU-only allocation weight 1 and each GPU allocation weight
0. With one slot, two CPU-only jobs can take turns but can't run
together. Interrupting a GPU job might free host RAM. Its weight in
this particular calculation is already zero.

### Why this accounts for every order of return

Hold the weights, device assignments and wait order fixed. Imagine
letting jobs finish in any order the graph permits, without admitting
new work. Each step removes one sink.

First, all the jobs available at any one step form an antichain.
If one could still reach another, the first would still be waiting.
So no step can cost more than the heaviest antichain.

For the other direction, pick *any* antichain *S*. Can we arrange for
exactly those jobs to be available together?

1. Keep the jobs in *S* and every job that can reach one of them.
   In the four-job example, choosing {B, C} also keeps A.
2. Let the other jobs finish, one sink at a time. In the example,
   that means finishing D. This step always works. An outside job
   with a path into the kept set would itself have been kept. As
   long as any outside jobs remain, following arrows among them
   must end at an outside sink.
3. Every kept job outside *S* still waits for a member of *S*.
   No member of *S* can wait for a kept job, since that would give
   it a path back to itself or to another member of *S*.

The remaining sinks are exactly *S*. That proves the formula in
both directions. It's the exact worst case allowed by the order.
Real jobs may finish sooner, and the next scheduling decision can
change the order. Each proposed change gets its own calculation.

## Will the whole job fit?

For each resource *r*, the peak must fit its available budget
*M*<sub>r</sub>. Check host RAM once, then check the memory of each GPU
separately. Two cards with room for 6 GiB each still can't accept a
request for 12 GiB on one card.

<math display="block" aria-label="For every resource r, the peak R sub r of G must be at most the available budget M sub r."><msub><mi>R</mi><mi>r</mi></msub><mo stretchy="false">(</mo><mi>G</mi><mo stretchy="false">)</mo><mo>≤</mo><msub><mi>M</mi><mi>r</mi></msub><mspace width="1em"/><mtext>for every </mtext><mi>r</mi></math>

Testing the peaks separately works even when they occur at different
times. If any group exceeds a limit, the peak for that resource exceeds
it too. If every peak fits, every group fits every limit.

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

Memory is only half the test. Every incomparable pair must also be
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

In the chain A → B → C, suppose you manually pause B while it's
waiting. Once B's allocation can be released, should we erase both
arrows?

That would leave A and C unrelated. Now replace the 4 GiB C in our
first chain with an 8 GiB job. Erasing both arrows would suddenly
commit 20 GiB for A and C on a 16 GiB card. All we did was remove
a job.

GDAC connects each job that waited directly for B to each job B
waited for, then removes B. Here that leaves A → C. Every old path
through B has a replacement, and every replacement stands for a
path that already existed. Reachability among the surviving jobs is
unchanged. Every antichain left was already an antichain before the
removal, so at fixed weights the peak can only stay the same or fall.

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
arrows can make more pairs incomparable, which is why GDAC has to
recompute the peaks and check sharing.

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

### Look for new paths

Let *W*<sub>G</sub>(*u*) be the set of jobs reachable from *u* in
the current graph. For a proposed graph *G′*, compare the two sets.

<math display="block" aria-label="Delta of u is the set of jobs reachable from u after the change, excluding those already reachable before it."><mi>Δ</mi><mo stretchy="false">(</mo><mi>u</mi><mo stretchy="false">)</mo><mo>=</mo><msub><mi>W</mi><msup><mi>G</mi><mo>′</mo></msup></msub><mo stretchy="false">(</mo><mi>u</mi><mo stretchy="false">)</mo><mo>∖</mo><msub><mi>W</mi><mi>G</mi></msub><mo stretchy="false">(</mo><mi>u</mi><mo stretchy="false">)</mo></math>

For every *v* in Δ(*u*), *v* must be allowed to preempt, *u* must
be able to yield, and the current priority of *v* must be **strictly
higher** than that of *u*. An allocation held in place, for example
while GDAC is unsure whether its process has stopped, cannot yield.
The planner checks all new paths, including those that pass through
other jobs.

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
It only needs to consider sets of mutually incomparable direct
targets. If X already waits for Y, making Y wait for the new job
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

On **development builds**, another card can take independent work
during that checkpoint. Suppose a trainer needs 24 GiB of RAM, its
replacement needs 48 GiB and the host has 64 GiB. A job on the other
card that needs 16 GiB fits alongside either one. A job that needs
32 GiB fits today but would block the replacement, so it waits.
GDAC also checks the GPU sets, CPU-only slots, queue protections,
sharing, exclusivity and recovery commitments before admitting work.

Once the handoff succeeds, you can follow the original training
job with `gdac job ID`. Its next attempt runs your resume command
with access to the same `outputs/` directory.

## Computing the peak without listing every group

At this point you can [work out the two plans by hand](#try-the-model-on-two-snapshots).
For *n* unrelated jobs, though, all 2<sup>*n*</sup> subsets are
antichains. How does GDAC find the heaviest one without trying
them all?

Take a single resource and write *w*(*v*) for its charge. Start
with the sum *T* of all the charges. In the four-job example, that's
42 GiB. Each time two jobs take turns using a GiB of memory, we
can count that GiB once for the pair. To see how much we can subtract,
we'll build a separate graph for a **maximum flow** calculation.

### Matching the memory that jobs can reuse

A flow sends units from a source to a destination through arrows
with capacities. Whatever enters an intermediate vertex must leave
it. Make a left copy and a right copy of each job. A unit passing
from a left copy to a right copy pairs two charges that can use
the same capacity at different times.

| Arrow | Capacity |
| --- | --- |
| Source → left copy of *u* | *w*(*u*) |
| Left copy of *u* → right copy of *v* whenever *u* ≺ *v* | min(*w*(*u*), *w*(*v*)) |
| Right copy of *v* → destination | *w*(*v*) |

Each copy has its own limit. A job in the middle of a chain can
reuse memory from one job and pass it on to another. The two copies
let us count both savings. The capacities are byte counts, so even
a very large allocation needs just two vertices.

Why use **every reachable pair** in the middle row? Take the chain
A → B → C with requests of 12, 1 and 12 GiB. Only one job can run at
a time. We know the peak must be 12 GiB.

![Flow from the source through left A or B to right B or C, then to the end. Left A connects to both right B and right C.](../../../assets/preemption/wait-flow.svg)

The drawing leaves out the two copies that can't carry any flow.
Left C has no way out, and right A has no way in.

Cover up the diagonal arrow from left A to right C. Each of the
two remaining paths goes through a copy of B, which has a limit
of 1 GiB. We could match at most 2 GiB, giving a supposed peak
of 25 − 2 = 23 GiB.

Put the diagonal back. Match 1 GiB from A to B, 1 GiB from B to C
and another 11 GiB from A to C. The small job in the middle no
longer limits how much the other two can reuse. That gives
25 − 13 = 12 GiB, as expected.

Let *F* be the largest flow the network can carry. GDAC uses Dinic's
algorithm to find it. The peak for our resource is

<math display="block" aria-label="The peak equals the total weight minus the maximum flow."><mi>R</mi><mo stretchy="false">(</mo><mi>G</mi><mo stretchy="false">)</mo><mo>=</mo><mi>T</mi><mo>−</mo><mi>F</mi></math>

In the four-job example, match 8 GiB from A to B and 4 GiB from A
to C. Then match 8 GiB from B to D and 6 GiB from C to D. That saves
26 GiB. We already know B and C together require 16 GiB, so we
can't improve on 42 − 26 = 16 GiB.

### Why the two formulas agree

A **cut** partitions the flow network into a source side and a
destination side. Its cost is the capacity of the arrows crossing
from the source side to the destination side. Every flow is bounded
by every cut. The maximum flow equals the cheapest cut. One way to
see the equality is to follow paths that still have room, including
backward steps that undo flow. When the destination is unreachable,
the reachable vertices form the source side of a cut. Every arrow
leaving that side is full and no flow comes back across the cut.

For the proof, give each middle arrow capacity *T* + 1. This
changes no feasible flow, since the two endpoint limits already
bound what can pass between them. A cheapest cut will never cross
a middle arrow. Cutting all arrows out of the source costs only *T*.

Now we can translate in both directions.

**From a cut to an antichain.** Take a cheapest cut. Collect the
jobs whose left copy is on the source side and whose right copy
is on the destination side. They form an antichain. A path between
any two would have put a middle arrow across the cut. Every job
outside this set pays at least its weight into the cut, either at
the source or at the destination. The set weighs at most *R*(*G*),
so the cut costs at least *T* − *R*(*G*).

**From an antichain to a cut.** Choose a heaviest antichain *S*.
Let *D* be all jobs reachable by one or more arrows from members
of *S*. The sets are disjoint. On the source side, put the source,
the left copies of *S* and *D*, and the right copies of *D*.
Put everything else on the destination side. No middle arrow
crosses because every job reachable from *S* or *D* belongs to *D*.
Jobs in *S* cost nothing, jobs in *D* pay at the destination,
and all other jobs pay at the source. This cut costs exactly
*T* − *R*(*G*).

Together the two bounds give *F* = *T* − *R*(*G*). That is why
subtracting the maximum flow gives exactly the memory needed for
the heaviest possible group.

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

Before running the command, pick the jobs you expect to see together.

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

Why might the reason for render mention **32 GiB**? The planner tried to
add a 16 GiB render to a plan that already accounted for 16 GiB. Render's
own request is still 16 GiB.

#### Change one number

Give inference 5 GiB instead. Will its high priority let it delay training?

```sh
sed 's/"vram": "4 GiB"/"vram": "5 GiB"/' examples/recovery.json | gdac plan -
```

<details>
<summary>Check your prediction for 5 GiB</summary>

Only training resumes. Together the two jobs would need 17 GiB. Inference
has priority 10, but it cannot initiate preemption. This node also has
strict queueing enabled, so render cannot skip the waiting inference job
on the same GPU.

Just before recovery, a memory monitor might show 16 GiB free. GDAC must
also ask **how much can I give to another job while still letting training
return?** Here the answer is 4 GiB.

</details>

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
together. Can render go first?

```sh
gdac plan examples/nested.json
```

Yes. Look for `Interrupt inference` and `Start render`. Render has higher
priority than both the job it interrupts and the training job it delays
indirectly.

With no further changes, render runs first, then inference resumes, then
training resumes. Only one of the three runs at a time. The largest request
is 14 GiB, which is why the plan reports a peak commitment of 14 GiB.

#### Lower the render priority to 5

Render still outranks inference. Is that enough?

```sh
sed 's/"priority": 6/"priority": 5/' examples/nested.json | gdac plan -
```

<details>
<summary>Check your prediction for priority 5</summary>

This time there is no interruption. Inference keeps running. Letting
render go first would give training one more job to wait for, and render
now **ties** training. GDAC requires strictly higher priority than every
job that would acquire a new wait, even a job that has already stopped.

If you see **27 GiB** in the waiting reason, add training's 14 GiB to
render's 13 GiB. The planner has to leave room for training to return
when inference finishes. Render cannot make training wait any longer.

</details>
