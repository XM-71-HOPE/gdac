---
title: The Mathematics of Preemption
description: Derive the peak resource commitment from a wait graph. Prove the maximum-weight antichain formula and compute it with a flow network.
tableOfContents:
  maxHeadingLevel: 2
prev: false
next: false
---

This appendix is optional. [Preemption and Recovery](/gdac/book/preemption-and-recovery/)
covers the decisions you can observe from the queue. Here we'll work
out why those decisions leave room for every allowed order of return.

We can start with a 16 GiB card and three jobs. A needs 12 GiB.
B needs 14 GiB and preempts A. C needs 4 GiB and preempts B. Only
C is running, but the scheduler has promised to let B come back
before A. The largest demand along this sequence is 14 GiB.
An independent job that needs 2 GiB could stay through all three
runs, provided everyone can share.

A slightly more interesting case is one in which two jobs can
return together. Now we need a way to describe every group of jobs
that might need memory at the same time.

## The wait graph

An **allocation** is the claim a job has on a node. A preempted job
keeps its allocation, even while no process is running for it.
Draw an arrow A → B when A must wait for B. In our example we get
a chain.

![A (12 GiB) waits for B (14 GiB), which waits for C (4 GiB).](../../../assets/preemption/wait-chain.svg)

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

## A group that can return together

Consider a different history. B takes over from A. C joins B with
permission to delay A as well. D then interrupts both B and C.
All four allocations still exist.

![A (12 GiB) waits for B and C (8 GiB each). Both wait for D (14 GiB).](../../../assets/preemption/wait-diamond.svg)

| Allocation | GPU memory | Host RAM | Waits directly for |
| --- | ---: | ---: | --- |
| A | 12 GiB | 24 GiB | B and C |
| B | 8 GiB | 8 GiB | D |
| C | 8 GiB | 8 GiB | D |
| D | 14 GiB | 32 GiB | Nobody |

D is the only sink. Removing it exposes B and C as sinks. They
could return together and require 16 GiB. Neither needs to wait
for the other. A still has to wait, even if B finishes much
earlier than C.

## From a group to an antichain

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
many small ones. In the table above, D alone sets the peak for host
RAM at 32 GiB. For GPU memory, B and C together set the peak at
16 GiB.

Alpha 3 also applies this calculation to CPU-only slots.
Give each CPU-only allocation weight 1 and each GPU allocation weight
0. With one slot, two CPU-only jobs can take turns but can't run
together. Interrupting a GPU job might free host RAM. Its weight in
this particular calculation is already zero.

## Why this accounts for every order of return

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

## Several resources on the same graph

For each resource *r*, the peak must fit its available budget
*M*<sub>r</sub>. Check host RAM once, then check the memory of each GPU
separately. Two cards with room for 6 GiB each still can't accept a
request for 12 GiB on one card.

<math display="block" aria-label="For every resource r, the peak R sub r of G must be at most the available budget M sub r."><msub><mi>R</mi><mi>r</mi></msub><mo stretchy="false">(</mo><mi>G</mi><mo stretchy="false">)</mo><mo>≤</mo><msub><mi>M</mi><mi>r</mi></msub><mspace width="1em"/><mtext>for every </mtext><mi>r</mi></math>

Testing the peaks separately works even when they occur at different
times. If any group exceeds a limit, the peak for that resource exceeds
it too. If every peak fits, every group fits every limit.

## Changing the order

Memory is one constraint. The same order also lets us test exclusivity.
By the preceding construction, two incomparable jobs can both be
sinks at the same time. If they conflict on a card, or one reserves
the entire node, a feasible plan must prevent that overlap. Testing
pairs suffices because every sharing conflict has two participants.

### Removing a vertex

Consider A → B → C. If we release B's allocation while C is still
running, simply deleting both edges would make A and C incomparable.
At 12 GiB for A and 8 GiB for C, the new peak would be at least
20 GiB. The act of releasing an allocation would have made a valid
16 GiB plan infeasible.

For every direct predecessor *p* of the departing vertex *x* and
every direct successor *q*, add *p* → *q* if that edge is missing.
Then remove *x*. Every path through *x* can now use one of these
shortcuts. Conversely, a path using a shortcut can be expanded into
a path in the original graph through *x*. Reachability among all
remaining vertices is unchanged.

Consequently every antichain in the new graph was already an
antichain in the old graph. At fixed weights, releasing an allocation
this way can only lower the peak or leave it unchanged. The same proof
covers a vertex with several incoming and outgoing edges.

A recovery is a different operation. Clearing the returning job's
outgoing edges can create new incomparable pairs. GDAC checks the
resulting graph afresh, including both the resource peaks and
exclusivity.

### Adding a wait

A single extra edge can delay many jobs. In A → B, adding B → C
also makes C reachable from A. To find the jobs affected by a
proposal, compare the two reachability relations.

Let *W*<sub>G</sub>(*u*) be the set of jobs reachable from *u* in
the current graph. For a proposed graph *G′*, compare the two sets.

<math display="block" aria-label="Delta of u is the set of jobs reachable from u after the change, excluding those already reachable before it."><mi>Δ</mi><mo stretchy="false">(</mo><mi>u</mi><mo stretchy="false">)</mo><mo>=</mo><msub><mi>W</mi><msup><mi>G</mi><mo>′</mo></msup></msub><mo stretchy="false">(</mo><mi>u</mi><mo stretchy="false">)</mo><mo>∖</mo><msub><mi>W</mi><mi>G</mi></msub><mo stretchy="false">(</mo><mi>u</mi><mo stretchy="false">)</mo></math>

For every *v* in Δ(*u*), *v* must be allowed to preempt, *u* must
be able to yield, and the current priority of *v* must be **strictly
higher** than that of *u*. An allocation held in place, for example
while GDAC is unsure whether its process has stopped, cannot yield.
The planner checks all new paths, including those that pass through
other jobs.

The comparison concerns **new** waits. Changing a priority never
makes the existing graph cyclic. A proposed reversal has to remove
the old wait, add the new one and pass the checks on the resulting
graph. A candidate containing a cycle is invalid.

## Computing the peak without listing every group

For the four jobs in our diagram we can list every possible group.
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

Try this cut on the four-job diagram. Choose B and C as the heaviest
group for GPU memory. The only job reachable from them is D. The left
copies of B, C and D go on the source side, along with the right copy
of D. Two arrows now cross the cut. The source pays 12 GiB for the
left copy of A, and the right copy of D pays 14 GiB at the destination.
The cut costs 26 GiB, exactly the flow we constructed earlier.

Together the two bounds give *F* = *T* − *R*(*G*). That is why
subtracting the maximum flow gives exactly the memory needed for
the heaviest possible group.

## Cost of the calculation

Let *n* count allocations on one node, including suspended allocations.
The implementation stores reachability in an *n* × *n* Boolean table.
For each possible intermediate vertex it checks which pairs of vertices
can reach each other through that vertex. Filling the table takes
at most O(*n*³) time and O(*n*²) space.

The flow network has 2<i>n</i> + 2 vertices and at most 2<i>n</i> + <i>n</i>(<i>n</i> − 1)/2
forward edges. The quadratic term counts comparable pairs, including
indirect ones. One pair can contribute at most one direction because
the graph is acyclic. Memory amounts appear as capacities. Changing
a request from 1 GiB to 80 GiB doesn't add vertices.

For a graph with *V* vertices and *E* edges, a general bound for
Dinic's algorithm is O(*V*²*E*). In each phase a breadth-first search
assigns levels. The algorithm pushes flow along level-increasing paths
until no shortest path has capacity left. The shortest distance to the
destination then increases, so there are fewer than *V* such phases.
Within a phase, each successful path saturates an edge and costs at
most O(*V*) steps. Cursors skip edges already exhausted in that phase.
This gives the bound above and, for our network, an O(*n*⁴) upper
bound for **one peak calculation** on a dense relation.

We can use the same reachability table with different weights for
RAM, each GPU and the CPU-only slot limit. A complete scheduling round
can examine many placements and proposals, each with its own graph.
The cost of this calculation alone gives no bound on the number of
proposals the scheduler considers.

## Checking the result independently

The test `TestPeakAgainstAllReturnOrders` in
`internal/scheduler/graph_test.go` builds every subset of forward
arrows on one through five vertices in a fixed topological order.
It enumerates possible sets of sinks by letting eligible allocations
finish in every permitted order. That gives it an independent way to
find the largest charge it ever has to accommodate.

For each graph the test assigns every combination of weights drawn
from 0, 4 and 9 GiB. Zero matters because a job can use one GPU and
still affect the order of jobs using another. The test compares the
largest observed sum with the flow calculation in 254,253 cases.

From a source checkout with Go installed, run the test without using
cached results.

```sh
go test -count=1 ./internal/scheduler -run '^TestPeakAgainstAllReturnOrders$'
```

This tests the planner's arithmetic. To see the effect in the CLI,
[compare the two offline snapshots](/gdac/book/preemption-and-recovery/#try-the-model-on-two-snapshots).
To observe an interrupt and a resume in real processes, use
[the handoff exercise](/gdac/guides/test-preemption/) on a private
node with simulated GPU capacity.
