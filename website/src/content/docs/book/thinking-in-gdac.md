---
title: Thinking in GDAC
description: Tell a job from an attempt, a check from a submission, and a scheduling decision from an observed result.
---

A job can pass `gdac check` and still have to wait in the queue.
The check tells you whether a node could run the job if it were idle.

For example, a job that needs 12 GiB of GPU memory fits on a 16 GiB card.
If another job already holds 8 GiB and can't be interrupted, only 8 GiB
remains. You can see why the new job is waiting with `gdac plan --live`.

## Ask one question at a time

| Question | Command | What you learn |
| --- | --- | --- |
| Could this job fit? | `gdac check FILE` | Which online nodes match at idle capacity, given the available inputs. |
| Have I asked GDAC to run it? | `gdac jobs -a` | Which jobs the network knows about, including closed jobs. |
| What would run next? | `gdac plan --live` | The proposed starts, recoveries and waits for the current queue. |
| What happened to my job? | `gdac job ID` | Its observed state and any reported reason for waiting. |

Use these four commands with a running network. To create a job, run
`gdac submit FILE`. A successful submission gives you a job ID.
Keep it. If your terminal closes, you can use that ID to check on the same
work from a client with access to the network.

If a job needs packages from another machine, use
`gdac check FILE --auto-transfer` to include possible sources. The check
leaves the files in place. Use the same option on `gdac submit` to
allow the transfer. See [exit codes](/gdac/reference/commands/#reading-results-in-scripts)
if you run the check in a script.

A plan describes a moment in time. Another job may finish or arrive before
the next scheduling decision. Running `plan` repeatedly has no effect on
your place in the queue.

## Follow the job across attempts

If training gives way to an image generation job and then resumes,
the training job has **two attempts**. The first attempt ran the start command. The second
runs the resume command under the same job ID. Submitting the file again
would create a new job with its own ID and output directory.

To make a checkpoint available to the next attempt, save it in `outputs/`.

| Location inside the job | Lifetime | Example |
| --- | --- | --- |
| `inputs/` | Declared, read-only inputs | Training data |
| `outputs/` | Shared across attempts of this job | A checkpoint the resume command can read |
| `tmp/` | Fresh on each attempt | A scratch file that can be discarded |

A name like `train` is convenient while the job is open. After it closes,
another job can take the name. Record the full ID if you need to fetch
the right checkpoint tomorrow.

## A request can take time

You run `gdac pause train`. GDAC acknowledges your request. The job still
looks busy. Your trainer may be writing several gigabytes of checkpoint data.
Check `gdac job train` for the observed state before relying on the pause.

The same rule helps when a node drops off the network. An `unknown` job
might still be running. GDAC keeps its reservation while it reconciles
the evidence. Submitting a replacement could run the work twice.

## What survives an interruption?

The job keeps its ID and output directory. After preemption it also
keeps a claim on its original GPU. That claim matters even while a
different job is using the card.

To see how GDAC picks that card in the first place, start with
[Resources and Placement](/gdac/book/resources-and-placement/).
If you're following a job that has already given way, you can skip
ahead to [Preemption and Recovery](/gdac/book/preemption-and-recovery/).
