---
title: Check a node before running jobs
description: Check local runtimes, decide whether a rented host can run trusted jobs under Unix accounts and test a small workload before moving data.
prev: false
next: false
---

A rented machine can give you a perfectly good Python prompt and
still refuse to start Python inside Bubblewrap. It's worth finding
out which kind of machine you rented before sending it a dataset.

The commands here require **Beta 1**. Alpha releases require
Bubblewrap for Native and venv.

## Check the machine that will run the command

After `gdac init` or [joining a network](/gdac/guides/add-a-worker/),
run this on the Compute or Worker.

```sh
gdac runtime check --all
```

For example, a workstation with Bubblewrap and uv might report

```text
Runtimes on desk
  native      available (bubblewrap)
  venv        available (bubblewrap)
  docker      unavailable  Docker CLI or engine unavailable
```

You can submit a Native job on this machine. If you want Docker,
start the engine and run `gdac runtime check docker`. That refreshes
Docker's result alone. Native and venv have separate results even
when they use the same backend.

All three runtimes come configured. **You can go straight from
`gdac init` to `gdac start`.** The daemon checks them at startup.
A running daemon performs subsequent checks itself and publishes
the results with its next node report. From another machine, use
`gdac node inspect desk` to read that report.

On a stopped node the check uses the caller's account and environment.
Use the account that will run `gdacd`. The result is a preview and
doesn't change the next startup. To select a different node directory,
put `--dir NODE_DIR` after the runtime name or `--all`. Checks are
local. You can't trigger them with `--via` or from the dashboard.

For scripts, run `gdac --json runtime check native` and read
`runtimes.native.status`. A completed check exits successfully even
when it reports `unavailable`. The scheduler skips that node for new
jobs known to need the unavailable runtime. Running jobs continue.
If a job names an environment package, the node may first need to
obtain the definition to find out which runtime it uses.

A check doesn't run your training command, install dependencies,
reserve a GPU or copy data. A specific interpreter, input directory
or CUDA operation can still fail when you try the job.

### Waiting for the original backend

Suppose you paused a training run that used Bubblewrap. After a
restart the node reports `available (unix)`. It can start new Native
jobs, but your training run still needs Bubblewrap. GDAC keeps the
original environment and waits. If the scheduler interrupted training
to make room for another job, it also keeps your place on the GPU.

Restore Bubblewrap on that node and run `gdac runtime check native`
there. For a venv job, run `gdac runtime check venv`. A job that
started under Unix can keep using its Unix identity when Bubblewrap
becomes available again, provided the node still permits it.

## When Bubblewrap is unavailable

If Bubblewrap is missing and the host permits user namespaces,
[install and test it](/gdac/installation/#prepare-to-run-jobs) first.
Some providers restrict namespace creation in their containers.
One rental we tested supported Landlock ABI 8. Two more with
the same GPU model refused namespace creation and had no usable
Landlock interface. The Unix backend needs neither feature.
If the provider offers a mode without a GPU, check there
first and repeat the check after moving to a different host.

### Decide who can run code here

On a machine dedicated to people and programs you trust, the local
administrator can allow Native and venv to use separate low-privilege
Unix identities. This permission applies to **every eligible job**,
including queued work and dependency builds. Bubblewrap still takes
precedence when it works. Docker keeps its own execution model.

A Unix job can reach anything its account and groups can access,
including files outside its working directory, local services and
host shared memory. An undeclared dataset readable by the same group
may be readable by the job. Keep private keys, tokens and control
files private. Never put credentials in a package.

GDAC protects managed inputs against writes. For `package link`,
the host administrator controls access to the original files.
An input that is group-writable on disk may still be writable by the
job. Give the job group read access only, or import a managed copy.

The scheduler still accounts for RAM and GPUs. The runtime sets
`CUDA_VISIBLE_DEVICES` from the allocation. Programs must honor it.
A program that ignores the variable may reach other devices, even
from a CPU-only job. Leave the option off if you need stronger limits.

### Enable Unix execution locally

Start with a stopped, dedicated node. The Unix backend requires a
root-owned daemon and a private node directory. The daemon must be
able to switch to unprivileged user and group IDs. The job itself
runs under its own numeric identity.

1. Reserve UID and GID pairs **45000 through 49095** and a separate
   read group **44999** for this deployment. Check other services,
   network accounts and containers sharing these IDs. GDAC checks
   local account files and ID mappings. It creates no login accounts.
   Each Unix job keeps its pair across attempts and after environment
   cleanup. The default range can accommodate 4,096 distinct jobs.
   When the range fills up, preparing a new Unix job fails.
2. Install both executables somewhere the job identities can reach.
   Use a dedicated deployment outside private home directories. For
   example, choose `GDAC_ROOT=/srv/gdac` **before enrollment**. The
   read group needs search permission on `/srv/gdac` and
   `/srv/gdac/nodes`. On a newly created private deployment, the
   administrator can give just these two directories group 44999
   and mode `0710`. Keep the node directory itself private. GDAC
   handles access inside it. Leave home directory permissions alone.
3. Enable the option before receiving managed copies. New copies can
   receive group read access as they arrive. If GDAC can't verify the
   read group, the node can still store the copy privately. A Unix job
   may then be unable to read it. Existing copies and external
   directories keep their original permissions.

For a worker named `lab` in that deployment, run locally as root.

```sh
gdac node allow-unsandboxed on --dir /srv/gdac/nodes/lab
gdac runtime check --all --dir /srv/gdac/nodes/lab
```

Check for `available (unix)` or `available (bubblewrap)` on the runtime
you need. Some hosts block the `close_range` system call. The Unix
backend can still start if it can list the open descriptors in
`/proc/self/fd` and verify that each one above standard error will
close on execution. If both methods fail, the runtime stays unavailable.

Start the worker only when you're ready for queued jobs.

```sh
gdac start --dir /srv/gdac/nodes/lab
```

To withdraw permission, let jobs finish, stop the daemon and run
`gdac node allow-unsandboxed off` with the same directory. Stopping
the daemon alone doesn't stop existing commands. A network Admin
can't change this setting remotely.

The local field is `allow_unsandboxed` in the node's `config.json`.
It defaults to false. Old experimental Unix grants don't enable it.
For a different reserved range set `unix_first`, `unix_last` and
`unix_read_gid` before first use. Choose up to 4,096 pairs in
10000–65533 and a separate group in that interval. Keep the range
stable for the deployment. Drain experimental workers with their
original binaries before upgrading.

### The daemon can read my files. Can the job?

A successful [package link](/gdac/book/working-with-packages/) tells
you the daemon could register the directory. The job needs search
permission on every parent directory and read access to the files.
A readable dataset under a private home can still be unreachable.
Put shared data in a dedicated location the read group can reach.

## Test the workload

Start with a disposable network and synthetic inputs. On a single
Compute node with CPU jobs enabled, run `gdac start` and wait for
`gdac nodes` to show the node is ready. From its Operator or Admin
client, try a command that records which node ran it.

```sh
gdac check --ram 128MiB -- 'echo "$GDAC_NODE_ID" > outputs/node.txt'
gdac submit --ram 128MiB -- 'echo "$GDAC_NODE_ID" > outputs/node.txt'
```

Replace `JOB_ID` with the returned ID. Run `gdac job JOB_ID` until it
succeeds and releases its allocation. Export to a new directory.

```sh
gdac job export JOB_ID ./result
cat ./result/node.txt
```

For a Worker, add `--node-id lab` before `--` in both commands, using
the worker's actual ID. Keep using the network's Operator or Admin
client. A newly enrolled worker's own client normally has no queue
access. See [Add a worker](/gdac/guides/add-a-worker/).

- For a data loader, try the application's Python version and worker
  count. Check that a batch reaches the parent. Starting a child process
  alone won't exercise every queue or shared memory operation.
- For GPU work, run a small calculation and verify the device and
  result. A CPU check can't tell you whether a driver will initialize.
- For a service, keep the server in the foreground and test its
  listener on the execution node. A running job may still be loading
  weights. The client doesn't forward ports to your laptop.

Repeat the checks if the provider moves the instance or changes the
devices it exposes. See [what we've tested on rented containers](/gdac/transparency/#testing-on-rented-containers)
for the limits of the current evidence.

## Test a GPU

For a worker called `lab` with a CUDA build of PyTorch installed for
the system Python, try this small calculation. It requests exclusive
use of a single card so you can check the result on an idle GPU.
You can request shared access or multiple cards for other jobs.

```toml
name = "check-cuda"

[requires]
ram = "2 GiB"

[requires.node]
id = "lab"

[requires.gpu]
count = 1
vram = "2 GiB"
exclusive = "gpu"

[commands]
start = """
exec python3 -c 'import torch
x = torch.tensor(7, device="cuda")
print((x * 6).item())'
"""
```

Save this as `check-cuda.toml`. Use `gdac check check-cuda.toml`, then
`gdac submit check-cuda.toml`. The actual job should print `42` in
`gdac logs JOB_ID`. A successful check alone can't tell you whether
PyTorch can initialize the driver.

If Python lives in the administrator's home directory, leave that
directory private. You can declare a self-contained Python distribution
as a [read-only input](/gdac/book/working-with-packages/) and use
`exec inputs/python/bin/python3 inputs/code/train.py`. Include the
libraries it needs. A venv with links back to the original interpreter
won't work as a portable tree.

Some PyTorch versions look up a username when creating the compiler
cache, even when you only construct an SGD optimizer. A numeric job
identity may have no username. If you see `No username set in the environment`,
put this line before `exec` in each training command.

```sh
export TORCHINDUCTOR_CACHE_DIR="$GDAC_TMP/torchinductor"
```
