---
title: Installation
description: Build GDAC on Linux, identify your alpha release and try a scheduling decision without starting a daemon.
---

You type commands into **`gdac`**. The **`gdacd`** daemon runs on a
node. Keep the two programs together so `gdac start` can find the
matching daemon. Use the same release on all machines.

For a new installation, build `v0.1.0-alpha.3` from source. If you
already have the [Alpha 1 pilot archive](#use-the-linux-amd64-archive),
you can use it for the introductory exercises.

## Build from source

Use Linux with Go 1.26 or later and Make. If you need a fresh checkout,
clone the repository first.

```sh
git clone https://github.com/XM-71-HOPE/gdac.git
cd gdac
```

In a clean clone, select the release tag before building. If you've already
extracted the Alpha 3 source archive, skip `git switch`. Start in the
directory containing `go.mod` and `examples/`. The first build may download
Go modules.

```sh
git switch --detach v0.1.0-alpha.3
go version
make build
export PATH="$PWD/bin:$PATH"
gdac --version
```

The build writes both programs to `bin/`. [Check the revision](#check-the-revision)
before adding a node to an existing network.

## Use the Linux amd64 archive

The original pilot archive contains **`v0.1.0-alpha.1`**. Its file
name and `VERSION` file still use the original pilot name, `v0.1.0`.
Use the revision below to identify the build.

Open Bash in the directory containing the archive and its `.sha256`
file. Use a fresh directory for extraction. Check the archive first.

```sh
sha256sum -c gdac-v0.1.0-linux-amd64.tar.gz.sha256
```

Continue only if the check prints `OK`. Extract the files and check the
contents against the included manifest.

```sh
tar -xzf gdac-v0.1.0-linux-amd64.tar.gz
cd gdac-v0.1.0-linux-amd64
sha256sum -c SHA256SUMS
```

If all files pass, put the included programs on your path for this shell.

```sh
export PATH="$PWD/bin:$PATH"
gdac --version
```

## Check the revision

`gdac --version` prints the Git revision recorded when the client was
built. In a clone with the Alpha 3 tag, compare the two revisions.

```sh
git rev-parse --verify 'refs/tags/v0.1.0-alpha.3^{commit}'
gdac --version
```

The full commit ID should match. For the earlier releases, compare
the first seven characters with the table. The original pilot builds
predate a Git metadata change. Each pilot revision identifies the same
source tree as the tag in its row.

| Git tag | Tag revision | Pilot build | What this version adds |
| --- | --- | --- | --- |
| `v0.1.0-alpha.3` | See command above | — | CPU-only jobs, output publication, package roots and storage limits. |
| `v0.1.0-alpha.2` | `1e646e3` | `26df1f4` | Entry nodes can also store and transfer packages. |
| `v0.1.0-alpha.1` | `c5ff3fe` | `c6cf9ac` | GPU jobs and Entry nodes that relay requests. |

Builds without Git metadata can report `devel`. A build from `main`
can have a later revision. A `+modified` suffix means two builds at
the same revision can differ.

To check whether your client understands the [Alpha 3 commands](/gdac/reference/commands/#added-in-alpha-3),
look for `max-cpu-only-jobs`, `roots` and `storage` in `gdac help node`
and `--publish` in `gdac help submit`. Use the same pair of binaries
across the network.

## Upgrade a network

**Upgrade the whole network together.** GDAC doesn't support rolling
upgrades. An older voting host can discard fields it doesn't recognize
when it saves the queue, including Alpha 3 publication reservations.

Schedule a maintenance window. Stop submissions and let critical work
finish. Stop every old daemon before starting any new ones. Install the
same release of both programs on each host. Keep an offline machine
disconnected until you've updated it too.

Start the updated voting hosts first, followed by Workers and Entries.
Allow a few seconds for old sessions to expire. Check `gdac nodes`
for an `online` report before querying roots or storage. Nodes that
run jobs should also report `ready`. Check `gdac jobs -a` before
submitting more work. The revision printed by
`gdac --version` identifies only the local client.

## Try an offline plan

Stay in the extracted directory or the source root. Both include the
same planner examples. In a new shell, repeat the `export` from that
directory.

```sh
gdac plan examples/recovery.json
```

Look for `Simulation only` and two proposed actions, `Start inference` and
`Resume training`. The CLI read a file and calculated a schedule. It ran no
job and reserved no GPU. You can [explore this example](/gdac/book/preemption-and-recovery/)
without any further setup.

## Prepare to run jobs

The [first job](/gdac/your-first-job/) runs a real shell command on your CPU.
It needs `/bin/sh`, Bubblewrap, and a Linux kernel with `openat2` and
unprivileged user namespaces available to your account.

```sh
bwrap --version
bwrap --unshare-user --ro-bind / / /bin/sh -c 'echo ready'
```

If the second command prints `ready`, Bubblewrap can create a user namespace
and run a shell. If it prints a permissions error, check the host's namespace
policy with its administrator. You can still run offline plans. This small
probe only checks part of the execution environment.

## Optional user installation

From a **source checkout**, you can keep both commands on your path
across shells. The following writes to `~/.local/bin` and replaces existing
copies of `gdac` and `gdacd` there.

```sh
make install
export PATH="$HOME/.local/bin:$PATH"
command -v gdac
gdac --version
```

Add that directory to your shell's startup configuration if needed. The
examples stay in the source checkout. Installing the programs leaves the
daemon stopped.

If you run experiments through an AI agent, [install the GDAC skill](/gdac/guides/install-agent-skill/)
for that agent. You can check the setup before starting a node.
