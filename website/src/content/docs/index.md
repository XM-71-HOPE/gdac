---
title: GDAC documentation
description: Schedule GPU jobs on a Linux workstation or a small cluster. Learn how to install GDAC, submit jobs and resume interrupted work.
---

GDAC schedules GPU and CPU-only jobs on Linux workstations and small
clusters. You submit a command and its resource requirements to a shared
queue. GDAC decides when and where the job can run.

Already connected to a network? Open the [terminal dashboard](/gdac/guides/dashboard/)
with `gdac tui` to follow jobs, or use `gdac tui --overview` to watch
GPU and memory usage.

## Where GDAC fits

We designed GDAC for people running experiments on their own workstations
and for small groups sharing a few GPU servers. You can queue work from
several projects, set priorities and [resume interrupted training](/gdac/book/preemption-and-recovery/).

Setting up GDAC on a single workstation is fairly straightforward.
`gdac init` generates the local configuration and credentials.
The workstation schedules and runs jobs itself, so there's no separate
server or database to set up.

On a small cluster, all machines share one queue. Each job runs on
[a single machine](/gdac/book/what-is-gdac/#a-note-on-other-schedulers),
even if it uses several GPUs. The [operators](/gdac/book/trust-and-access/)
should trust one another because they can stop each other's jobs and
read each other's logs and outputs.

For large clusters or jobs that span multiple machines, we recommend
you check out [Slurm](https://slurm.schedmd.com/overview.html)
for batch scheduling or [Kubernetes](https://kubernetes.io/docs/concepts/overview/)
with [Volcano](https://volcano.sh/docs/home/introduction/) for containerized
batch workloads. If you already use Kubernetes and need GPU quotas for
different teams, see [Kueue](https://kueue.sigs.k8s.io/docs/concepts/cluster_queue/).

## Getting started

[Install GDAC v0.1.0-alpha.4](/gdac/installation/) from a package, archive or source.
If you already have GDAC, [check your revision](/gdac/installation/#check-the-revision).
Sections marked **Beta 1** cover the development build. They include
[running a comparison on the same GPUs](/gdac/book/resources-and-placement/#run-the-comparison-on-the-same-cards),
[expanding long fields in the dashboard](/gdac/guides/dashboard/)
and [checking a worker before you send it data](/gdac/guides/runtime-setup/).

You can inspect a scheduling decision without starting the daemon or
using a GPU. With a DEB or RPM, use `/usr/share/doc/gdac/examples/recovery.json`
as the path below.

```sh
gdac plan examples/recovery.json
```

The plan shows which jobs would start, resume or wait. To run a command
and retrieve its output, follow [Your First Job](/gdac/your-first-job/).

## The GDAC Book

### I. The Basics

1. [What Is GDAC?](/gdac/book/what-is-gdac/) starts with a script that waits
   for a free GPU and follows it as it grows into a scheduler.
2. [From a Command to a Job](/gdac/book/from-a-command-to-a-job/) submits
   two runs of the same trainer with different learning rates.
3. [Working with Packages](/gdac/book/working-with-packages/) registers
   the code and dataset separately, then transfers both to another node.
4. [Setting Up an Environment](/gdac/book/setting-up-an-environment/) chooses
   the Python interpreter and libraries that run the command.
5. [Thinking in GDAC](/gdac/book/thinking-in-gdac/) follows one job through
   two attempts and explains what its result can tell you.

### II. Managing Jobs

6. [Job Lifecycle](/gdac/book/job-lifecycle/) shows how to save a checkpoint
   halfway through training and upload the model at the end.
7. [Dependencies](/gdac/book/dependencies/) arranges for an evaluation to
   start after both models are ready.

### III. Scheduling

8. [Resources and Placement](/gdac/book/resources-and-placement/) works out
   which two of three GPUs a trainer will get.
9. [Priorities and Queues](/gdac/book/priorities-and-queues/) explains why
   a job can wait even when the card it needs is free.
10. [Preemption and Recovery](/gdac/book/preemption-and-recovery/) shows
    how GDAC makes room for urgent work and brings training back.

### IV. Data and Environments

11. [Package Versions and Replicas](/gdac/book/packages-and-replicas/)
    explains which version a job reads and when GDAC moves files.
12. [Environments and Outputs](/gdac/book/environments/) looks at what
    six runs can share and what each keeps for itself.
13. [From Preprocessing to Training](/gdac/book/from-preprocessing-to-training/)
    publishes a dataset once for all six runs.

### V. Nodes and Networks

14. [Nodes and Networks](/gdac/book/nodes-and-networks/) adds a rented GPU
    to a home network for the weekend.
15. [Trust and Access](/gdac/book/trust-and-access/) explains why a machine
    can run your jobs even when its client can't read the queue.
16. [Availability and Recovery](/gdac/book/availability-and-recovery/)
    follows a running job through a lost connection.

### Appendix

[A. The Mathematics of Preemption](/gdac/book/the-mathematics-of-preemption/)
derives the memory calculation from the order in which jobs can resume.

## Guides

- [Find out why a job is waiting](/gdac/guides/diagnose-a-wait/).
- [Follow a job with `gdac tui`](/gdac/guides/dashboard/).
- [Reuse a job or save a template](/gdac/guides/templates/).
- [Install the GDAC skill for your AI agent](/gdac/guides/install-agent-skill/).
- [Interrupt a real process and verify its checkpoint](/gdac/guides/test-preemption/).
- [Add a worker on loopback](/gdac/guides/add-a-worker/).

## Command help

Use the [command reference](/gdac/reference/commands/) to find a command
by task. In a terminal, ask for help with the full command name.

```sh
gdac help submit
gdac help package transfer
```

For examples by command, browse or download the [tldr pages](/gdac/reference/quick-reference/).
The [job file reference](/gdac/reference/job-file/) lists the
TOML fields and their defaults. For JSON results, exit codes and
retries, see [Scripting the CLI](/gdac/automation/scripts/).

Updating an earlier script? See [CLI changes since the early builds](/gdac/reference/commands/#updating-older-scripts).

## Working with an AI agent

Despite all the effort we've put into making GDAC easy to understand
and use, you might still want an AI agent to help you manage your network.

If you've given an agent access to a machine on your network, you
could ask it a question like this one.

> My job `train` needs 8 GiB of GPU memory. I can see 10 GiB free
> on `desk`. Why is the job still waiting? Show me what you find
> without changing anything.

The agent can look up commands with `gdac help` and compare the
job's status (`gdac job train`) with the scheduler's [live plan](/gdac/book/thinking-in-gdac/#ask-one-question-at-a-time)
(`gdac plan --live`).

[Set up your agent](/gdac/guides/install-agent-skill/), then try
[a question you can check offline](/gdac/automation/agents/#try-a-question-offline).

## About this project

See [how we test a scheduling rule](/gdac/development/testing/),
[Transparency](/gdac/transparency/) and [Acknowledgments](/gdac/acknowledgments/).
