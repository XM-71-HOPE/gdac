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
- **[Following a job](/gdac/reference/job-file/#following-a-job)** requires
  Beta 1. The example submits a second job by the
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

## Testing on rented containers

### Training on one physical GPU

We tested the Beta 1 development build on an AutoDL container with
one RTX 4080 SUPER. A voter and a Worker ran in the same container.
Bubblewrap was unavailable. We enabled [Unix execution](/gdac/guides/runtime-setup/)
on the test Worker and checked that CUDA opened the GPU GDAC assigned.

We trained a small linear model with PyTorch 2.12.1. Halfway through
one run we paused it. In another, a higher-priority job took the card.
Both runs resumed from a checkpoint. They processed the same 32 samples
in the same order and finished with exactly the same parameters and
optimizer momentum as the uninterrupted run. We also tested cancellation
and forced termination.

We repeated the uninterrupted run and the pause test with two Python
processes loading data. The results matched again. Only the main
training process used CUDA. After the tests the card returned to its
initial memory usage.

### A worker on another network

In a separate test, a workstation scheduled training on a rented
RTX 4080. The worker could accept SSH connections but couldn't reach
the voting node at its advertised address. We used a private build
that could direct that connection through an SSH tunnel. **Beta 1
doesn't include this routing change.** Before renting a worker, check
the [network requirements](/gdac/guides/add-a-worker/#using-two-physical-machines).

GDAC transferred the code and two datasets. We copied a compressed
Python environment over SSH and imported it on the worker against
the original package digest. Under the Unix backend, the job could
read all four inputs. Attempts to open existing files in each input
for writing failed. Three PyTorch models each ran for 16 steps and
reloaded a checkpoint. In a longer run on the same GPU, the model
and optimizer state at step 8 matched the short run.

The container denied access to the process memory reports GDAC
uses for RAM accounting. The job report showed `unknown` for RAM
and continued to report GPU memory.

### Earlier experiments

The following rental tests used earlier prototypes. The current
Unix backend relies on ordinary file permissions. It no longer uses Landlock.

Two rented Linux containers denied the namespace setup that the Alpha
releases use for Native and venv. On one of them we tested Landlock with
small, synthetic inputs. Two unprivileged users took turns reading the
same file. Each could write its own output and could not open the other
user's private directory.

We then ran the same CPU job in a local virtual machine and in a rented
AutoDL container without a GPU. In each test, an experimental GDAC worker
ran the command under a separate Unix identity with Landlock enabled.
The job could read its linked dataset but couldn't append to it. Given
the path to a neighboring file, it could tell the file existed but
couldn't read it. We checked the exported result and the input digest.

On a rented machine with one RTX 4080 SUPER, the first three jobs could
open the GPU device but failed to initialize CUDA. In a later experimental
build the launcher let the command read its own memory map. The shell
used `exec` to start the test program in the same process. Two jobs ran a
small CUDA kernel and exported the expected result of 42. In both cases
the GPU UUID reported by CUDA matched the one GDAC assigned.

These tests kept the voter and worker on the same host. Only one GPU
was visible, so we couldn't test access to an unassigned card. We also
haven't run a CUDA program that starts its own GPU workers under this
policy.

We tried [a Python process pool](/gdac/guides/add-a-worker/#try-a-python-worker-process)
on a local worker using Bubblewrap. Both Alpha 4 and the development
build passed. We also tested pause and resume in the development build.
The interrupt script asked the Python process to save a checkpoint over
a Unix socket in `tmp/`. The next attempt read the checkpoint from
`outputs/` and started a fresh pool. This worked in Native and venv.

In a separate virtual machine we tried the experimental Landlock
policy with Python 3.15. A short private directory with permission to
create sockets let `forkserver` start a child. A process pool still
failed when Python tried to create a lock. The pool worked once we
gave the attempt a private `/dev/shm` mount.

Two later rentals with the same GPU model denied namespace creation
and had no usable Landlock interface. We stopped at preflight on both.
A successful test on one rental doesn't tell us which kernel features
the next one will have.

### What we've tested with Unix permissions

We ran two rounds of tests in a local virtual machine with no external
network, no Bubblewrap and no Landlock. The worker refused Unix execution
until the local administrator enabled it. With the worker running, a
[manual check](/gdac/guides/runtime-setup/) detected a change in directory
permissions and reported the runtime available again after we restored
access.

The jobs couldn't read a private test key, the node configuration or
another job's private output. They could read a neighboring file that
their group had permission to read, even though it wasn't an input.
Managed inputs rejected writes.

Native and venv both ran Python 3.15 process pools. We tested queues,
loopback connections and Unix sockets. With two simulated GPUs we also
tested placement, preemption and recovery. These tests didn't run CUDA.

In a separate local test with Bubblewrap, two PyTorch CPU jobs each
used two data loader processes. We stopped one job by force and paused
and resumed the other. Its final result matched a continuous run.
That test used simulated GPU capacity and the default backend.

The Alpha downloads still require [Bubblewrap for Native and venv](/gdac/installation/#prepare-to-run-jobs).
We have yet to verify training on multiple physical GPUs or execution
on a live Docker engine.

## When a page and the CLI disagree

The introductory exercises work with Alpha 1 through Beta 1. [Storing packages
on an Entry](/gdac/book/packages-and-replicas/#can-you-close-the-laptop)
requires `v0.1.0-alpha.2` or later. Compare `gdac --version` with
the [release revisions](/gdac/installation/#check-the-revision).
For a grouped command, use its full path, such as `gdac help package verify`.

GDAC requires a [coordinated network upgrade](/gdac/installation/#upgrade-a-network).

If you suspect a security issue, follow the
[security policy](https://github.com/XM-71-HOPE/gdac/security/policy)
to report it privately. Keep the details out of public issues and pull requests.

For other discrepancies, include the revision, a minimal example,
what you expected and what happened. Remove private paths, credentials,
invitations and sensitive job output. The repository's `DEVELOPMENT.md`
records which scenarios have been tested and the limits of those checks.
