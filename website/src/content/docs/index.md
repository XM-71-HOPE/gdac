---
title: GDAC documentation
description: Install GDAC, submit a GPU job on Linux and understand scheduling and recovery.
---

GDAC schedules GPU and CPU-only jobs on Linux GPU hosts. You submit a
command and its resource requirements to the queue. GDAC decides when
and where the job can run.

Already connected to a network? Open the [terminal dashboard](/gdac/guides/dashboard/)
with `gdac tui` to follow jobs, or use `gdac tui --overview` to watch
GPU and memory usage.

## Getting started

[Build GDAC v0.1.0-alpha.3](/gdac/installation/#build-from-source).
If you already have GDAC, [check your revision](/gdac/installation/#check-the-revision).
You can inspect a scheduling decision without starting the daemon or
using a GPU.

```sh
gdac plan examples/recovery.json
```

The plan shows which jobs would start, resume or wait. To run a command
and retrieve its output, follow [Your First Job](/gdac/your-first-job/).

## The GDAC Book

1. [What Is GDAC?](/gdac/book/what-is-gdac/) follows a script that waits
   for a free GPU as it grows into a scheduler.
2. [From a Command to a Job](/gdac/book/from-a-command-to-a-job/) turns
   a training command into a job with versioned inputs and resource requests.
3. [Thinking in GDAC](/gdac/book/thinking-in-gdac/) explains how to follow
   one job across multiple attempts.
4. [Resources and Placement](/gdac/book/resources-and-placement/) shows how
   GDAC chooses a complete set of GPUs for a job.
5. [Priorities and Queues](/gdac/book/priorities-and-queues/) explains why
   a job can wait even when the card it needs is free.
6. [Preemption and Recovery](/gdac/book/preemption-and-recovery/) derives
   the rules for interrupting jobs and reserving enough memory to bring them back.
7. [Job Lifecycle](/gdac/book/job-lifecycle/) follows two successful
   exits of a trainer and explains why only one starts an upload.
8. [Dependencies](/gdac/book/dependencies/) shows how to order work
   and what happens if a prerequisite fails.
9. [Packages and Replicas](/gdac/book/packages-and-replicas/) follows
   two editions of a dataset across machines.
10. [From Preprocessing to Training](/gdac/book/from-preprocessing-to-training/)
    shows how a CPU-only job can supply six trainers in Alpha 3.
11. [Environments and Outputs](/gdac/book/environments/) explains
    which files and Python libraries survive a pause.
12. [Nodes and Networks](/gdac/book/nodes-and-networks/) looks at
    adding a machine you intend to give back.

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
