# GDAC Dispatches All Compute

GDAC is a GPU scheduler for Linux workstations and small clusters.
You can queue experiments, set priorities and monitor GPU usage across
machines from a single terminal.

With GDAC, your training and inference tasks can share a GPU when
there's enough GPU memory and system RAM for both.
If you need the whole card for higher-priority work, GDAC can interrupt
training and resume it afterward using the commands you provide.

[Installation](#installation) · [Quick start](#quick-start) · [Features](#features) · [Documentation](https://xm-71-hope.github.io/gdac/) · [Operator guide](OPERATIONS.md) · [Command reference](website/src/content/docs/reference/commands.md) · [tldr pages](tldr/README.md)

## Installation

The download examples use Alpha 4. See the [Beta 1 release notes](RELEASE_NOTES.md)
for the changes under test, including automatic runtime checks and an
optional Unix backend for trusted machines without Bubblewrap.

On the [releases page](https://github.com/XM-71-HOPE/gdac/releases),
look for [DEB or RPM packages](website/src/content/docs/installation.md#install-a-deb-or-rpm)
or [portable archives](website/src/content/docs/installation.md#install-from-an-archive)
for Linux x86-64 and ARM64. Each includes the client, daemon and examples.
Download the matching file and `SHA256SUMS` to verify it before installation.

To build `main` from source, use Linux, Go 1.26 or later and Make.

```sh
git clone https://github.com/XM-71-HOPE/gdac.git
cd gdac
make build
export PATH="$PWD/bin:$PATH"
gdac --version
gdacd --version
```

This builds the client (`gdac`) and daemon (`gdacd`) in `bin/` and puts
them on the current shell's path. For a user installation, `make install`
writes both programs to `~/.local/bin`, replacing any existing copies.

If your clone includes the [Alpha 4 tag](website/src/content/docs/installation.md#build-from-source),
you can build that release by running `git switch --detach v0.1.0-alpha.4`
before `make build`. Use the same version on every machine.
[Upgrades](OPERATIONS.md#upgrade-a-network) require a coordinated restart.

## Quick start

This setup uses an NVIDIA GPU visible to `nvidia-smi` and
[Bubblewrap with unprivileged user namespaces](website/src/content/docs/installation.md#prepare-to-run-jobs).
If you're renting a container, [check the runtime](website/src/content/docs/guides/runtime-setup.md)
before moving your data.
On a single workstation, `gdac init` creates a local queue and generates
the configuration and credentials in `~/.gdac`.

If you plan to [connect other machines](OPERATIONS.md#add-a-node-to-a-running-network),
set `--my-host` during initialization. The default address is `127.0.0.1`.

```sh
gdac init
gdac start
gdac nodes
```

Once `gdac nodes` shows `local` as `ready`, run the
[`hello` example](examples/hello.toml). The commands below use paths
relative to the checkout or extracted directory. If you installed a DEB
or RPM, use `/usr/share/doc/gdac/examples/` wherever you see `examples/`.

```sh
gdac submit examples/hello.toml
gdac jobs -a
```

After it succeeds, use the ID printed by `gdac submit` to read the log
and export the output to a new directory.

```sh
gdac logs JOB_ID
gdac job export JOB_ID ./result
cat ./result/greeting.txt    # Hello from local
```

Open [`gdac tui`](OPERATIONS.md#interactive-dashboard) to manage the queue.
`gdac stop` stops the local daemon without cancelling running jobs.
After a reboot, run `gdac start` again. Installation does not enable autostart.

**Without a GPU**, you can preview a schedule offline with
`gdac plan examples/placement.json` or run shell commands on a
[private node with simulated GPU capacity](OPERATIONS.md#run-a-private-development-node).

## Features

- **GPU placement.** Request a single GPU, several matching GPUs on one
  host, or exclusive access to a machine. On hosts that allow sharing,
  jobs can run side by side when their memory requests fit.
- **Preemption and recovery.** You control which jobs can interrupt others
  and which can give way. GDAC [keeps track of the resources](website/src/content/docs/book/preemption-and-recovery.md)
  a preempted job will need when it returns.
- **Job dependencies.** Start an evaluation after training succeeds or
  run a report after the job closes, even if it failed.
- **Repeatable GPU placement (Beta 1).** Compare runs on the
  [same physical cards](website/src/content/docs/reference/job-file.md#following-a-job)
  even when you don't know which GPUs will be free at the start.
- **Versioned packages.** [Register a dataset in place](OPERATIONS.md#register-a-dataset-where-it-already-lives)
  or copy it into managed storage. Jobs can request a specific version
  and opt into automatic transfers.
- **CPU-only jobs.** [Preprocess a dataset once](OPERATIONS.md#from-preprocessing-to-training)
  and publish the result for several training jobs to use.
- **Per-job environments.** Jobs can share a Python environment definition
  while keeping their own writable environments across pauses and resumes.
- **Multiple machines.** Add a worker to run jobs or connect a laptop to
  manage the queue. A majority of voting hosts can elect a new scheduler
  if the current one goes offline.
- **Terminal and scripting interfaces.** Inspect GPU usage, read logs and
  control jobs in the dashboard over SSH. Use [JSON reports](website/src/content/docs/automation/scripts.md)
  in scripts or [install the GDAC skill](website/src/content/docs/guides/install-agent-skill.mdx)
  for your agent.

## Scope and limitations

GDAC is designed for a single workstation or a small cluster. Each job
runs on one host, even if it uses several GPUs.

For large clusters or jobs that span multiple hosts, we recommend
[Slurm](https://slurm.schedmd.com/overview.html) or
[Kubernetes](https://kubernetes.io/docs/concepts/overview/) with
[Volcano](https://volcano.sh/docs/home/introduction/).

Operators must trust one another. They can read each other's job logs
and outputs. Voting hosts define the network.
Workers have access to the commands and data of the jobs they run.
See the [security policy](SECURITY.md) for the full trust model and
private vulnerability reporting.

Checkpointing is application-specific. Test your interrupt and resume
commands before relying on them for a long run.

We have tested GDAC on a single NVIDIA workstation and on local networks
with simulated GPU capacity. Multi-GPU training, rented hosts and the
experimental Docker runtime still need [validation](DEVELOPMENT.md).

## Documentation

- [The GDAC Book](website/src/content/docs/book/what-is-gdac.md) explains the ideas behind the scheduler.
- [The job file reference](website/src/content/docs/reference/job-file.md) lists the TOML fields and their defaults.
- [The operator guide](OPERATIONS.md) covers deployment, package management and troubleshooting.
- [The site guide](website/README.md) covers local previews and full-text search.

Use `gdac help` for the command index or ask for a specific operation
with `gdac help package transfer`.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development and testing
instructions, the [design notes](docs/design/README.md) for implementation
decisions, and [Transparency](website/src/content/docs/transparency.md)
for how we use AI in this project.

## Acknowledgments

The Rust Book, Pro Git and Git's command line shaped how we designed
GDAC and wrote its documentation. We're grateful to their authors and
to the [other projects and communities](website/src/content/docs/acknowledgments.md)
we learned from.

## License

GDAC is free software. You may redistribute it and modify it under the
[GNU Affero General Public License](LICENSE) as published by the Free
Software Foundation, either version 3 of the License or, at your option,
any later version (`AGPL-3.0-or-later`). GDAC comes without any warranty.
