---
title: Environments and Outputs
description: Choose a runtime, share an environment definition and decide where to put files that need to survive a pause.
---

Suppose two jobs use the same Python environment. Halfway through
the first one, a script installs another library. Will the second
job see it? What if you pause the first job and resume it tomorrow?

With GDAC's `venv` runtime, **the second job won't see the change.
The resumed job will.**

The jobs share a *definition*, the instructions for building the
environment. Each gets a private *instance* on the machine where it
runs. Resuming a job gives it a new attempt in its original instance.

## Which Python runs the script?

Here is the command from a job that takes two
[packages](/gdac/book/packages-and-replicas/) as inputs.

```toml
[commands]
start = "python inputs/code/train.py --data inputs/books"
```

GDAC runs each command string through `/bin/sh -c` with `/job` as
its working directory. The shell looks up `python` on `PATH`.
The **runtime** determines which programs it finds there.

| Runtime | Where the programs come from | What the node needs |
| --- | --- | --- |
| `native` (default) | The node's system directories, including `/usr/bin`. | Bubblewrap and the programs your commands use. |
| `venv` | A private Python environment first, then system tools. | Bubblewrap, `uv` and `/usr/bin/python3`. |
| `docker` | The selected container image. | A working Docker CLI and engine, with GPU support for physical cards. |

Docker support is experimental. See [the container requirements](#what-about-containers)
before choosing an image.

A native job can fail with `python: not found` even if the command
works in your terminal. Your interactive shell might have activated
a virtual environment in your home directory. The job starts with
its own path and home directory. If the node provides `python3`
and that's all you need, call `python3` directly.

For a script that uses Bash, write `bash inputs/code/train.sh` and
make sure Bash is available. With `venv`, a call to `python` inside
that script still finds the private interpreter unless the script
changes the path.

## Give one job a Python environment

If training needs a particular version of NumPy, you can add these
tables to the [job file](/gdac/reference/job-file/).

```toml
[environment]
runtime = "venv"

[environment.config]
manager = "uv"
dependencies = ["numpy==2.2.6"]
```

The node creates the venv with its system Python and uses `uv` to
install the dependencies. It can reuse downloaded files from a
cache on that node. Your command can stay exactly as it was.

If the code package already contains a locked uv project, there's
no need to keep a second list of dependencies. In the same
`[environment.config]` table, replace the `dependencies` line with

```toml
project = "code"
```

Here `code` is the alias under `[requires.package]`. GDAC runs
`uv sync --locked` against that project. An out-of-date lockfile
can fail preparation. Update it in your project and publish the
corrected input. You can also omit both `project` and `dependencies`
to start with an empty venv.

To check which interpreter you got, you can temporarily replace
the start command of a test job with this one.

```toml
[commands]
start = "python -c 'import sys; print(sys.prefix != sys.base_prefix)'"
```

With the private venv, `gdac logs JOB_ID` should print `True`.
Use the ID from the receipt. A short job can close before you
get back to the prompt.

An install in your `start` command happens at a different time.
By then you've been assigned a GPU, and an installation error that
causes the command to exit unsuccessfully counts as a failed run.
If the install succeeds, its changes to the venv stay with the job.
To make a dependency available to every new job, declare it in
the definition.

## Share a definition across jobs

Suppose training and evaluation need the same libraries. Put a
file called `gdac.toml` at the root of a new directory. Here's a
definition for Linux on x86-64.

```toml
name = "envs/train"
version = "1.0.0"
type = "environment"
runtime = "venv"

[config]
manager = "uv"
dependencies = ["numpy==2.2.6"]

[requires.node]
os = "linux"
arch = "x86_64"
```

Notice that the settings now go in `[config]`. This file describes
the environment itself. When the node prepares it, GDAC
checks the requested operating system and architecture. An optional
`gpu_vendor` in `[requires.node]` restricts the cards that can run
the job.

If the directory is `train-env` inside the default local node's
inbox, you can import it like any other package.

```sh
gdac package import "$GDAC_ROOT/nodes/local/inbox/train-env" envs/train@1.0.0
```

The name and version in `gdac.toml` must match the published package.
Replace the inline environment tables in each job with **one line
at the top**, before the first TOML table.

```toml
environment = "envs/train@1.0.0"
```

Use one exact version. The package travels under the reserved alias
`gdac-environment`. A transfer carries the definition and any files
you put in it. The destination still needs the tools and access
to the dependencies to prepare its own instance.

You can also put a locked uv project in the environment package.
With `runtime = "venv"`, a root `uv.lock` and neither a project
alias nor a list of dependencies, GDAC uses the environment package
itself as the project.

### What about containers?

For a Docker job, use `runtime = "docker"` under `[environment]`
and set `image` under `[environment.config]`. The node looks for
the image locally and can pull it during preparation. The image
needs `/bin/sh`, `sleep` and `ln` in addition to your programs.
GDAC starts the container and runs your command inside it.

The container's writable layer stays with the job. Resuming it
requires the same GPU bindings and input paths. Test that cycle
with your own image before relying on it. The pilot's adapter
tests used a simulated Docker CLI.

## When does GDAC prepare an instance?

Imagine both `desk` and `server` have the books and the environment
package. You see downloads on both machines, even though you only
submitted one job. Here's how to tell whether anything is wrong.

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
| `outputs/` | All attempts of this job share it. You can fetch it after closure and release. | Checkpoints, metrics, final weights. |

The shell also has `GDAC_INPUTS`, `GDAC_TMP` and `GDAC_OUTPUTS`
for use after a change of directory. Each command gets its own
shell. Use files to pass information from one command to another.

GDAC creates the output directory on the execution node. After the
job closes and releases its resources, use the full ID and a new
local directory to retrieve the files.

```sh
gdac fetch JOB_ID ./run-1
```

A failed or cancelled run can still have useful files. Keep the
node available until you've copied what you need. Submitting the
same specification again creates a new job with a separate output
directory.

You can preview unused environment instances with `gdac node gc desk`.
For example, if the job started on `server`, the unused instance on
`desk` may now be eligible. The instance needed by a paused job
stays protected. Adding `--apply` removes eligible instances and
leaves job outputs, package replicas and shared caches in place.
