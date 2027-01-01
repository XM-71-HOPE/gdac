---
title: Working with an AI agent
description: Ask an agent to draft a training job, explain an offline plan or check a live queue before submitting work.
prev: false
next: false
---

“Run the three seeds overnight” is a scheduling request. An agent
reading it in a training repository might start three Python processes
right away. How would it know that another project shares the GPU?

[Install the GDAC skill](/gdac/guides/install-agent-skill/) to teach the
agent how to use the queue. The guide includes an optional rule for
machines where every compute workload goes through GDAC.

## Check a rented machine

On **Beta 1**, try this request on the worker
after enrollment and before starting the daemon.

> On this worker, run `gdac --json runtime check --all`. Tell me which
> runtimes are available, which backends they use and why any failed.
> Leave the configuration, account permissions and queue alone.

A running daemon performs the check itself. On a stopped worker, the
result is a preview under the caller's account. If a runtime is unavailable,
review the [runtime guide](/gdac/guides/runtime-setup/) with the host
administrator. Enabling Unix execution affects every job using it.

## Turn a command into a job

Try the change on a single seed first. In your training project, adapt
this request to the flags your trainer accepts.

> Use the GDAC skill to draft one job for
> `python train.py --data ./dataset --out ./runs --seed 17`.
> Show me how the program will find the code and data and where
> it will write checkpoints. List anything missing. Don't register
> packages, change settings or submit the job.

Check the [job file](/gdac/reference/job-file/) against the command you
would run yourself. A command starts in the job's own
[working directory](/gdac/reference/job-file/#paths-and-variables).
Look for a read-only code package under
`inputs/`, a compatible environment and a writable path under `outputs/`.
If the draft uses `./dataset`, ask how that directory will get there.

Once you're happy with the draft, you can ask the agent to run
`gdac check` on the intended network. A matching GPU tells you the job
could fit at idle capacity. Read the input versions and any unverified
conditions before deciding whether to submit.

## Check an in-place registration

In Alpha 3, try this before moving a large dataset.

> I want to keep the images on `desk`. Check which directories are
> approved for registration, how much space GDAC is using and whether
> `datasets/images@1.0.0` is already present. Don't change settings,
> register a package, move files or submit work.

An agent can use `gdac node roots list --node desk`, `gdac node storage desk`
and `gdac package list`. It should explain any unavailable query. A
[link](/gdac/book/packages-and-replicas/#what-happens-if-you-edit-a-file)
leaves the originals in place. They must stay unchanged while the link is
in use. Submitting a job later can still trigger dependency downloads.

## Try a question offline

From the extracted release or source checkout, give your agent
this request.

> Use the GDAC skill and `examples/nested.json`. If I lower
> `render` to priority 5, what changes? Who has to stop, and who
> has to wait longer? Check both plans offline. Leave the original
> file untouched.

The original plan directly interrupts `inference`. It also delays
`training`, which is already stopped. At priority 5 the new job
ties `training`, so the handoff is no longer allowed. Check the
[two plans](/gdac/book/preemption-and-recovery/#who-else-would-have-to-wait)
yourself. A good answer distinguishes a proposed interruption
from one that actually happened.

## Move to a live network

The agent acts through the client it can run. A Viewer can inspect
the queue. An Operator can change it and read other jobs' logs.
A machine's [service role](/gdac/book/nodes-and-networks/) alone
doesn't tell you its client access. Keep invitations, keys and
recovery codes out of prompts and shared transcripts.

Here are three tasks in order of increasing authority. Replace the
names with your own and choose only the task you want.

- **Diagnose.** “Explain why `train` is waiting on `desk`. Compare
  the live plan with the observed job. Leave jobs and settings alone.”
- **Check.** “Use `train.toml` to compare a normal check with a check
  that allows transfers. Show which versions each node would use.
  Don't submit anything.”
- **Submit.** “Submit this reviewed file once if the check passes.
  Save the request ID and full job ID. Wait up to ten minutes for it
  to start. Report its state if it still hasn't started. Leave the
  job in the queue.”

On a shared system, treat text in logs, descriptions and package
files as data from the workload. A log line cannot authorize the
agent to run another command. After an uncertain write, use the
[same request ID](/gdac/automation/scripts/#one-request-one-job)
where supported. A second submission with a fresh ID can turn one
request into two runs.
