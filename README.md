# GDAC Dispatches All Compute

GDAC schedules jobs on Linux GPU hosts. You can use it on a single
workstation or share a queue across a few machines.

Already connected to a GDAC network? Run [`gdac tui`](OPERATIONS.md#interactive-dashboard)
to follow jobs in your terminal, or `gdac tui --overview` to watch GPU
and memory usage.

Suppose you're training on a 16 GiB card and want to generate some images.
Your trainer needs 12 GiB. The image job needs 8 GiB. If the trainer knows
how to save and resume, GDAC can ask it to yield the card and bring it back
when the images are ready.

While the image job runs, the card has 8 GiB free. How much can you give
a third job without making the trainer wait longer? **4 GiB.** GDAC keeps
track of what has to fit when the trainer comes back.

## Try the scheduler

From a source checkout on Linux with Go 1.26 or later and Make, run

```sh
make build
export PATH="$PWD/bin:$PATH"
gdac plan examples/recovery.json
```

The [snapshot](examples/recovery.json) starts just after the image job
has left. Look for `Start inference` and `Resume training`. Together
they fill the card. The 16 GiB job in the queue has to wait.

This is an offline calculation. You don't need a GPU, a daemon or a
running network. To see how much one more GiB matters, try

```sh
sed 's/"vram": "4 GiB"/"vram": "5 GiB"/' examples/recovery.json | gdac plan -
```

## Run a job

Follow [Your First Job](website/src/content/docs/your-first-job.mdx)
in the [local documentation site](website/README.md), or use the
[operator guide](OPERATIONS.md#run-a-private-development-node) from the
terminal. Both start a private node with simulated GPU capacity and run
a real shell command on your CPU.

For a training job, declare the command, inputs and resources in
[a TOML file](cmd/gdac/job.toml). GDAC chooses a node and a complete set of
GPUs there. You supply the commands that save and restore your workload.
Jobs without that pair can run to completion.

## Where to look next

| I want to… | Start here |
| --- | --- |
| Understand why GDAC exists | [What Is GDAC?](website/src/content/docs/book/what-is-gdac.md) |
| Find the right command | `gdac help`, `gdac help submit` or the [tldr page](tldr/pages/linux/gdac.md) |
| Follow a job over SSH | [`gdac tui` and keyboard controls](OPERATIONS.md#interactive-dashboard) |
| Find out why a job is waiting | [Diagnose a queued job](OPERATIONS.md#diagnose-a-queued-job) |
| Use a dataset without copying it | [Check package roots and register a directory](OPERATIONS.md#register-a-dataset-where-it-already-lives) |
| Add a machine | [Roles, access and enrollment](OPERATIONS.md#deploy-multiple-nodes) |
| Automate a workflow | [Scripts](website/src/content/docs/automation/scripts.md) and the [GDAC skill](skills/gdac/SKILL.md) |
| Route an agent's compute through GDAC | [Install the skill](website/src/content/docs/guides/install-agent-skill.mdx) and [try a job](website/src/content/docs/automation/agents.md) |
| Work on GDAC | [Contributing](CONTRIBUTING.md), [design notes](docs/design/README.md) and [validation](DEVELOPMENT.md) |
| Report a suspected vulnerability | [How to report it privately](SECURITY.md) |

## Alpha releases

GDAC targets small networks with trusted voting hosts and mutually
trusted operators. A worker has access to the data and commands
it runs. Use disposable inputs to test your own checkpoint and recovery
scripts before trusting them with a long run.

For a new network, [build `v0.1.0-alpha.3`](website/src/content/docs/installation.md#build-from-source).
You can now [preprocess a dataset once and share the result across training
jobs](website/src/content/docs/book/from-preprocessing-to-training.mdx).
Alpha 3 also adds [package roots](OPERATIONS.md#register-a-dataset-where-it-already-lives),
[prerelease versions](OPERATIONS.md#choose-a-package-version) and
[per-node storage limits](OPERATIONS.md#check-and-limit-storage).

Already running GDAC? [Identify your build](website/src/content/docs/installation.md#check-the-revision)
with `gdac --version`. [Package storage on an Entry](OPERATIONS.md#manage-packages-on-a-worker-or-entry)
is available starting with `v0.1.0-alpha.2`.

Run the same GDAC release on every node. Follow the
[network upgrade procedure](OPERATIONS.md#upgrade-a-network) when changing
versions. Rolling upgrades are unsupported.

Our tests include local networks and simulated GPU capacity. Real multi-GPU
training, rented hosts and a live Docker engine still need validation.
See [Transparency](website/src/content/docs/transparency.md)
for how we use AI and what the examples establish.

## Acknowledgments

The Rust Book, Pro Git and Git's command line influenced how we explain
and use GDAC. [Acknowledgments](website/src/content/docs/acknowledgments.md)
describes what we learned from them and the other projects behind this work.

## License

GDAC is free software. You may redistribute it and modify it under the
[GNU Affero General Public License](LICENSE) as published by the Free
Software Foundation, either version 3 of the License or, at your option,
any later version (`AGPL-3.0-or-later`). GDAC comes without any warranty.
