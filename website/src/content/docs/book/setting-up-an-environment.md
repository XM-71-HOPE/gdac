---
title: Setting Up an Environment
description: Choose the Python interpreter, install dependencies with uv and reuse an environment definition across jobs.
---

You can have the same training code and the same dataset on two
machines and still get quite different results from this command.

```sh
python inputs/code/train.py --data inputs/dataset
```

On your workstation the trainer starts. On the server the shell
reports `python: not found`. You open a terminal on the server, type
`python` and get a perfectly good Python prompt.

A terminal might run a shell profile, activate a virtual environment
and put its `bin/` directory at the front of `PATH`. A job starts with
its own working directory, home and search path. The **environment**
in the job file describes what should be available there.

## Which Python runs the script?

Here is the command as it appears in the job file. The aliases
`code` and `dataset` refer to the [input packages](/gdac/book/working-with-packages/).
The command can stay the same as you change environments.

```toml
[commands]
start = "python inputs/code/train.py --data inputs/dataset"
```

GDAC runs each command through `/bin/sh -c` in the job's working
directory. The shell looks up `python` on `PATH`. The **runtime**
determines which programs it finds there.

| Runtime | Where the programs come from | What the node needs |
| --- | --- | --- |
| `native` (default) | The node's system directories, including `/usr/bin`. | The programs your commands use. |
| `venv` | A private Python environment first, then system tools. | `uv` and `/usr/bin/python3`. |
| `docker` | The selected container image. | A working Docker CLI and engine, with GPU support for physical cards. |

Suppose you install uv on the server while GDAC is running. How
does GDAC find out? On **Beta 1**, run `gdac runtime check venv` on
the server. The daemon checks again and reports the result to the
network. It also checks all three runtimes each time it starts.
You'll still need the Python version your job requests.

Native and venv use Bubblewrap by default. Alpha releases require
it. On a rented server that won't run Bubblewrap, the administrator
can [allow Unix execution for trusted jobs](/gdac/guides/runtime-setup/).
You can use the same job file in either case.

Docker support is experimental. See [the container requirements](#what-about-containers)
before choosing an image.

If the node provides `python3` and that's all you need, you can
leave the environment section out and call `python3` directly.
For Python packages installed in your home directory, you'll need
to make those dependencies available to the job.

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
cache on that node. Use a version of
NumPy compatible with the interpreter on your nodes. Preparing an
environment can download dependencies, even when automatic transfers
of GDAC packages are disabled.

### Choose the interpreter

The default interpreter for the venv is `/usr/bin/python3`. With
**Alpha 3** you can add `python = "3.12"` under `[environment.config]`
to select `/usr/bin/python3.12`. The node must provide that executable.
GDAC won't download an interpreter to satisfy this setting. The
hardware and package check can pass on a node where the interpreter
is missing, since GDAC first tries to create the venv during preparation.

### Use a lockfile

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
By then you've been assigned resources, and an installation error that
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

For a local voting node called `local` with `GDAC_ROOT` set to its
deployment root, place that file in a directory named `train-env`
under the node's inbox. Check its contents before importing it.

```sh
gdac package import "${GDAC_ROOT:?}/nodes/local/inbox/train-env" envs/train@1.0.0
```

The name and version in `gdac.toml` must match the published package.
Replace the inline environment tables in each job with **one line
at the top**, before the first TOML table.

```toml
environment = "envs/train@1.0.0"
```

Use an exact version when the runs need the same environment. Alpha 3
also allows [input constraints](/gdac/reference/job-file/#prereleases-and-patterns-alpha-3)
such as `envs/train@1.*.*`. The package travels under the reserved alias
`gdac-environment`. A transfer carries the definition and any files
you put in it. The destination still needs the tools and access
to the dependencies to prepare its own instance.

You can also put a locked uv project in the environment package.
With `runtime = "venv"`, a root `uv.lock` and neither a project
alias nor a list of dependencies, GDAC uses the environment package
itself as the project.

If the package specifies an interpreter, the `python` setting goes
in `[config]` alongside `manager`. That option requires Alpha 3.

## What about containers?

For a Docker job, use `runtime = "docker"` under `[environment]`
and set `image` under `[environment.config]`. The node looks for
the image locally and can pull it during preparation. The image
needs `/bin/sh`, `sleep` and `ln` in addition to your programs.
GDAC starts the container and runs your command inside it.

The container's writable layer stays with the job. Resuming it
requires the same GPU bindings and input paths. Test that cycle
with your own image before relying on it. The pilot's adapter
tests used a simulated Docker CLI.

For a program that needs graphics, check the actual backend in a small
job first. An allocation alone doesn't establish that your program can
create a graphics context. A native or venv session doesn't inherit
your desktop display, its sockets or the environment of your terminal.
Use a node label to select a setup you have tested. Check one real frame
before starting a full data collection run.

A working Python environment is one of the things two training runs
can have in common. Their files and their histories are separate.
[Thinking in GDAC](/gdac/book/thinking-in-gdac/) follows those
differences from the moment you submit a job.
