---
title: Transparency
description: How the maintainer and AI assistants develop GDAC, verify examples and handle corrections.
prev: false
next: false
---

GDAC is a human-led project developed with AI assistance. The maintainer
defines the goals, decides how the scheduler should behave and takes
responsibility for what ships.

## Where AI contributes

AI assistants have proposed designs and technology choices, written and
reviewed code, run tests and drafted documentation. Some implementation
details originated in those proposals. The maintainer uses the results to
evaluate trade-offs and decide what to keep.

This disclosure applies across the documentation. Review varies by change.
A published page carries no guarantee of line-by-line human review.

## What the examples establish

- **Offline plans** use saved scenarios. You can check the scheduling
  decision without contacting a cluster or launching a process.
- **The first job** uses a real local daemon and shell with a simulated
  GPU budget. It checks that a small job can produce a file and that
  you can retrieve it. It tells you nothing about GPU throughput or
  whether a particular training program can resume correctly.
- **The package and worker exercises** use temporary directories
  and local daemons with virtual GPU budgets. Real commands read and
  write small files. The worker exercise runs both nodes on one host.
- **The [handoff exercise](/gdac/guides/test-preemption/)** runs a real
  counter and a second job against one simulated card. It checks the
  interrupt reason, the saved step and the finalization count.
- **[From Preprocessing to Training](/gdac/book/from-preprocessing-to-training/)**
  uses Alpha 3. A CPU-only job publishes three lines and
  a second job reads them with a virtual GPU allocation. The storage
  exercise uses tiny fixtures in a separate temporary network.
- **[Following a job](/gdac/reference/job-file/#following-a-job)** uses the
  Beta 1 development build. The example submits a second job by the
  first job's ID after it finishes. We compare the recorded node and
  GPU IDs on a virtual node. Tests with several simulated cards also
  check that a different card of the same model cannot replace one
  of the originals.

We also ran a development build on one physical Linux workstation with
an RTX 5060 Ti. A resumed CPU job produced the same checkpoint as an
uninterrupted run. GPU tests covered three training steps on a tiny
model, four headless Unity views, a VAE round trip and one short text
completion. Two applications needed their input files or paths corrected
before they ran successfully. These checks give no estimate of sustained
throughput or the disk cost of a full training run.

Before relying on automatic recovery, test your own interrupt and resume
commands on disposable work. Verify that the resumed program reads the
checkpoint and continues at the expected step.

## When a page and the CLI disagree

The introductory exercises work with Alpha 1 through Alpha 4. [Storing packages
on an Entry](/gdac/book/packages-and-replicas/#can-you-close-the-laptop)
requires `v0.1.0-alpha.2` or later. Compare `gdac --version` with
the [release revisions](/gdac/installation/#check-the-revision).
For a grouped command, use its full path, such as `gdac help package verify`.

We tested some operating system features separately on rented Linux
containers. Neither host allowed Bubblewrap to create the namespaces
needed by Native and venv. We have yet to validate a complete GDAC
training run on a rented container, a real multi-GPU training run or
a live Docker engine. GDAC requires a [coordinated network upgrade](/gdac/installation/#upgrade-a-network).

If you suspect a security issue, follow the
[security policy](https://github.com/XM-71-HOPE/gdac/security/policy)
to report it privately. Keep the details out of public issues and pull requests.

For other discrepancies, include the revision, a minimal example,
what you expected and what happened. Remove private paths, credentials,
invitations and sensitive job output. The repository's `DEVELOPMENT.md`
records which scenarios have been tested and the limits of those checks.
