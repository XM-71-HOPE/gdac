---
title: Environments and Outputs
description: Follow an environment from preparation through a pause, a second attempt and cleanup. See what six jobs can share.
---

You have six seeds to try with the same training program. You can
submit six jobs using one [environment package](/gdac/book/setting-up-an-environment/#share-a-definition-across-jobs).
If the first run installs a newer library halfway through, the
remaining five should still be comparable. If you pause that first
run, you'd like the newer library to be there when you resume it.

A writable `venv` gives both of those behaviors. The important
distinction is between the recipe for building an environment and
the copy a job actually uses.

## A definition, an instance and a session

The **definition** can live in a job file or in a versioned package.
It says which runtime to use, where to find dependencies and which
settings to apply. Six jobs can refer to exactly the same definition.

The **runtime** prepares an **instance** on a candidate node.
For a writable Python environment, that includes the installed files
of the job's own venv. A node can reuse cached downloads to build
several instances. Changing one of those private installations won't
update the others.

For each attempt the runtime opens a **session**. This is where the
commands see the job's input directories, its outputs, a fresh scratch
directory and the assigned GPUs. The interrupt command needs to reach
the same trainer that ran `start`. A later `resume` gets a new session
with the original instance.

| In the first job | After a successful pause and resume | In the other five jobs |
| --- | --- | --- |
| A library installed into the writable venv | Still installed | Only present if installed separately |
| A checkpoint at `outputs/latest.pt` | Available to the new attempt | Each job has its own `outputs/` |
| A stop signal at `tmp/stop` | Gone from the new session | Private to that attempt |
| A change to a variable made by `export` in `start` | Set it again in `resume` | Local to the shell that changed it |

A session can span several commands. Each command still starts a
separate shell. To pass a value to a later command, arrange for
that command to read it from a file with the appropriate lifetime.

## When does GDAC prepare an instance?

Both `desk` and `server` have the dataset and the environment package.
When the queue is quiet, you may see downloads on both machines for a
single submission. The scheduler can defer the choice of machine until
a copy is ready to use.

| Stage | What GDAC can do |
| --- | --- |
| `gdac check FILE` | Compare hardware and catalog entries. It leaves the files and environments untouched. |
| Submitted, before the first run | Eligible nodes with local inputs can verify the files and prepare instances in parallel. Preparation reserves no GPU. |
| Ready on one or more nodes | GDAC checks the current [placement rules](/gdac/book/resources-and-placement/#placement-order). At most one node gets the assignment. |
| After the command starts | The job keeps that node, the selected versions and the instance. Each resume opens a new session there. |

Submitting permits preparation, including downloads by uv or Docker.
`--auto-transfer` controls copies of **GDAC packages** between nodes.
Leaving it off won't keep a package installer offline.

If preparation fails on `desk` before the first run, `server`
can still qualify. If every candidate fails, look at `gdac job JOB`.
Once you've fixed the cause, `gdac retry JOB` lets GDAC try rejected
preparations again.

After the first run starts, losing the private instance is more
serious. Preparing another copy of the definition could lose the
library that the trainer installed. If the instance is missing when
GDAC tries to resume the job, the resume fails. Inspect the job and
its saved outputs before submitting a replacement.

## Six runs of the same program

Return to the six training jobs. On an Alpha 3 node with one GPU,
each needs the entire card. Preparing them all now would leave five
environments taking up space while the first run trains.

The node first asks which jobs it could dispatch if their environments
were ready. With one free GPU and equal priorities, that's the first
job. By default it builds one environment at a time and can prepare one
more job ahead. When the first job starts, the second still occupies
that extra place. Checking the queue again doesn't admit a third.

| Node setting | Default | What it limits |
| --- | --- | --- |
| `max-parallel-preparations` | 1 | Preparations in progress, including input verification. Must be positive. |
| `preparation-lookahead` | 1 | Extra waiting jobs already preparing or ready. Zero disables advance preparation. |

Preparation needs compatible hardware, satisfied dependencies and local
inputs. It reserves no capacity. Two eligible machines can still prepare
the same job. Lowering a limit leaves existing work in place. Once ready,
the job competes in the [usual placement order](/gdac/book/resources-and-placement/#placement-order).

### Sharing a read-only venv

For a first comparison, keep the default private venv and make
sure you can finish and resume a run without installing packages in
the start command. Then, on **Alpha 3**, you can ask for a read-only
venv. If you used the packaged environment from [Setting Up an
Environment](/gdac/book/setting-up-an-environment/#share-a-definition-across-jobs),
replace the top-level `environment = "envs/train@1.0.0"` line with
a table. Put it after any top-level settings such as `name`.

```toml
[environment]
package = "envs/train@1.0.0"
writable = false
```

The runtime can now reuse the same installed files for several jobs
on this node. The jobs can still save checkpoints, write logs and
create temporary files. Only the venv has become read-only.

Matching the environment name alone isn't enough. The runtime checks
the interpreter, uv, the environment definition and input digests.
Even a change to the dataset can prevent reuse. Jobs still have
separate directories and can run concurrently. Leave the default
writable venv in place if `start` installs anything into it.

Keeping the six jobs separate pays off if another GPU becomes
available. With one submission per seed, a second node can pick up
one of the remaining runs. A loop over six seeds inside a single
command would keep its original allocation for the entire loop.

## What survives a pause?

Suppose the interrupt command writes `tmp/stop` and the trainer
checks for that file after each step. If the file were still there
on resume, the trainer would stop all over again. If its checkpoint
were there too, a fresh directory would lose it.

Choose the directory by how long the file needs to live.

| Location | Who can use it | What to put there |
| --- | --- | --- |
| `inputs/ALIAS/` | Every attempt reads the selected package. | Code, training data, initial weights. |
| `tmp/` | Commands in the same attempt share it. The next attempt gets a fresh directory. | Stop requests, progress, scratch files. |
| `outputs/` | All attempts of this job share it. You can export it after closure and release. | Checkpoints, metrics, final weights. |

Suppose the trainer starts with `cd inputs/code`. Saving a checkpoint
to `outputs/latest.pt` would now put it under the code directory.
Use `"$GDAC_OUTPUTS/latest.pt"` to keep it in the job's output directory.
The [directory variables](/gdac/reference/job-file/#paths-and-variables)
hold absolute paths. Each command gets its own shell, so an interrupt
command starts back in the job's working directory.

For native and venv jobs, `HOME` points to the attempt's `tmp/`. A program
that usually reads a profile from your home directory will look in an
empty directory on its first run. Include the profile in a package and
pass its path under `inputs/` to the program.

What happens to the old `tmp/stop`? In Alpha 3 it can still be on disk
even though the resumed trainer can't see it. You can check the space
used by session files and other data under `breakdown_bytes.other` in
`gdac --json node storage NODE`.

In **Alpha 4 and later**, the node can remove the old
`tmp/` while the job is still paused. It waits for the attempt's commands
to finish and for confirmation that the attempt has released its resources.
If your interrupt command saves a checkpoint, write it to `outputs/`.
It will be there when the trainer resumes.

GDAC creates `outputs/` on the execution node. After the job closes
and releases its resources, you can copy the files to a new local
directory.

```sh
gdac job export JOB_ID ./run-1
```

If you only want the files in `outputs/metrics/`, add `--path metrics`.
That way you can compare runs without copying the checkpoints too.
Alpha 1 and 2 support only the full copy, with `gdac fetch JOB_ID ./run-1`.

A failed or cancelled run can still have useful files. Keep the
node available until you've copied what you need. Submitting the
same specification again creates a new job with a separate output
directory.

## Reclaiming disk space

You can preview unused environment instances with `gdac node gc desk`.
For example, if the job started on `server`, the unused instance on
`desk` may now be eligible. The instance needed by a paused job
stays protected. Adding `--apply` removes eligible instances and
leaves job outputs, package replicas and shared caches in place.

In Alpha 3, automatic cleanup defaults to **seven days from
the first confirmation that cleanup is safe**. An old instance first
assessed today gets its full retention period. An unused instance that
has definitively been replaced can be reclaimed sooner once outstanding
operations and permissions are settled. A shared base stays until its
last reference is gone. Use `gdac node gc desk --pin INSTANCE_ID` to
protect an instance. See [cleanup settings](/gdac/reference/commands/#set-preparation-and-cleanup-limits).

When several runs need to read a result, you can turn that result
into a package. [From Preprocessing to Training](/gdac/book/from-preprocessing-to-training/)
uses this to share the most expensive part of preparing a dataset.
