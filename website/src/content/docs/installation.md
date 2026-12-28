---
title: Installation
description: Build GDAC on Linux, identify your alpha release and try a scheduling decision without starting a daemon.
---

You type commands into **`gdac`**. The **`gdacd`** daemon runs on a
node. Keep the two programs together so `gdac start` can find the
matching daemon. Use the same release on all machines.

For a new installation, build `v0.1.0-alpha.2` from source. If you
already have the [Alpha 1 pilot archive](#use-the-linux-amd64-archive),
you can use it for the exercises.

## Build from source

Use Linux with Go 1.26 or later and Make. The build uses the source
in your current checkout. For Alpha 2, use the `v0.1.0-alpha.2` tag.
Start in the directory containing `go.mod` and `examples/`. The first
build may download Go modules.

```sh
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

`gdac --version` prints a Git revision. Compare its first seven
characters with the table. Builds without Git metadata can report
`devel`. A build from the tip of `main` can have a later revision.

| Git tag | Revision | Entry role |
| --- | --- | --- |
| `v0.1.0-alpha.2` | `26df1f4` | Relay requests and store packages. |
| `v0.1.0-alpha.1` | `c6cf9ac` | Relay requests. |

To [store packages on an Entry](/gdac/book/packages-and-replicas/#can-you-close-the-laptop),
update the network to Alpha 2 or later, starting with the voting hosts.
An older Entry can still relay requests during the upgrade. Allow a
few seconds for the previous session to expire after restarting it.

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
