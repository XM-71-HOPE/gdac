---
title: Installation
description: Install GDAC on Linux, identify your alpha release and try a scheduling decision without starting a daemon.
---

You type commands into **`gdac`**. The **`gdacd`** daemon runs on a
node. Keep the two programs together so `gdac start` can find the
matching daemon. Use the same release on all machines.

## Install from an archive

On the [releases page](https://github.com/XM-71-HOPE/gdac/releases),
look for the Linux archive for your machine and the accompanying
`SHA256SUMS`. You can check the architecture with `uname -m`.

| `uname -m` | Alpha 4 download |
| --- | --- |
| `x86_64` | `gdac-v0.1.0-alpha.4-linux-amd64.tar.gz` |
| `aarch64` | `gdac-v0.1.0-alpha.4-linux-arm64.tar.gz` |

If the release has no matching archive, [build from source](#build-from-source).
Open a shell in a fresh directory with just the two files. On ARM64,
change `amd64` to `arm64` below.

```sh
archive=gdac-v0.1.0-alpha.4-linux-amd64
sha256sum --check --ignore-missing SHA256SUMS
```

Check that the line for your archive ends in `OK` before unpacking it.
The second manifest covers the files inside the archive.

```sh
tar -xzf "$archive.tar.gz"
cd "$archive"
sha256sum -c SHA256SUMS
```

Once every file passes, put the two programs on your path for this shell.

```sh
export PATH="$PWD/bin:$PATH"
cat VERSION REVISION
gdac --version
```

The revision printed by `gdac` should match `REVISION`. You can now
[try an offline plan](#try-an-offline-plan). Installing GDAC leaves the
daemon stopped. Run `gdac start` after a reboot on an initialized node.

## Build from source

Use Linux with Go 1.26 or later and Make. If you need a fresh checkout,
clone the repository first.

```sh
git clone https://github.com/XM-71-HOPE/gdac.git
cd gdac
```

In a clean clone, select the release tag before building. If you've already
extracted the Alpha 4 source archive, skip `git switch`. Start in the
directory containing `go.mod` and `examples/`. The first build may download
Go modules.

```sh
git switch --detach v0.1.0-alpha.4
go version
make build
export PATH="$PWD/bin:$PATH"
gdac --version
```

The build writes both programs to `bin/`. [Check the revision](#check-the-revision)
before adding a node to an existing network.

## Identify the Alpha 1 pilot archive

The original pilot archive contains **`v0.1.0-alpha.1`**. Its file
name and `VERSION` file still use the original pilot name, `v0.1.0`.
Use the revision below to identify the build.

For this pilot only, use `sha256sum -c gdac-v0.1.0-linux-amd64.tar.gz.sha256`
before extraction. Check the included `SHA256SUMS` from inside the
extracted directory, then put its `bin/` on your path.

## Check the revision

`gdac --version` prints the Git revision recorded when the client was
built. In a clone with the Alpha 4 tag, compare the two revisions.

```sh
git rev-parse --verify 'refs/tags/v0.1.0-alpha.4^{commit}'
gdac --version
```

The full commit ID should match. For the earlier releases, compare
the first seven characters with the table. The original pilot builds
predate a Git metadata change. Each pilot revision identifies the same
source tree as the tag in its row.

| Git tag | Tag revision | Pilot build | What this version adds |
| --- | --- | --- | --- |
| `v0.1.0-alpha.4` | See command above | — | Inline shell commands, resource flags and automatic cleanup of released attempt scratch space. |
| `v0.1.0-alpha.3` | `322c0cc` | — | CPU-only jobs, output publication, package roots and storage limits. |
| `v0.1.0-alpha.2` | `1e646e3` | `26df1f4` | Entry nodes can also store and transfer packages. |
| `v0.1.0-alpha.1` | `c5ff3fe` | `c6cf9ac` | GPU jobs and Entry nodes that relay requests. |

Builds without Git metadata can report `devel`. A build from `main`
can have a later revision. A `+modified` suffix means two builds at
the same revision can differ.

For [inline shell commands](/gdac/reference/commands/#submit-a-script-alpha-4),
look for `--ram` and `--gpu-cards` in both `gdac help check` and
`gdac help submit`.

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

To keep both commands across shells, run `make install` in a source
checkout or run the following in the extracted binary directory.
Both methods **replace existing copies** of `gdac` and `gdacd` in
`~/.local/bin`. Follow the [upgrade procedure](#upgrade-a-network)
before replacing programs on a running network.

```sh
install -d "$HOME/.local/bin"
install -m 0755 bin/gdac bin/gdacd "$HOME/.local/bin/"
```

Then check which client the shell will use.

```sh
export PATH="$HOME/.local/bin:$PATH"
command -v gdac
gdac --version
```

Add that directory to your shell's startup configuration if needed. The
examples stay in the original directory. Installing the programs leaves the
daemon stopped.

If you run experiments through an AI agent, [install the GDAC skill](/gdac/guides/install-agent-skill/)
for that agent. You can check the setup before starting a node.
