---
title: Check a node before running jobs
description: Check Native and venv on an execution node, choose when to enable Unix identities and test a small workload before copying data.
prev: false
next: false
---

The time to find out whether a rented machine can run your job is
before you send it the dataset. A shell in the provider's terminal
may run Python perfectly well and still lack permission to start the
same interpreter inside Bubblewrap.

The examples below use **Beta 1**. Check
`gdac help runtime setup` on the execution node. Alpha releases
require Bubblewrap for Native and venv. They don't have this command.

If you need a GPU, start with a host where Bubblewrap works. On a
rented container that can't run Bubblewrap, the Beta 1 development
build has a narrower option for [one dedicated NVIDIA GPU](#one-dedicated-nvidia-gpu).
Check that `gdac help runtime setup` lists `--allow-unix-gpu`. Earlier
builds with only `--allow-unix` support CPU jobs on that backend.

## Check the machine that will run the command

Run setup **locally on the Compute or Worker**, using the account and
node directory you intend to use for `gdacd`. For a new network, run
it after `gdac init`. For a disposable CPU test on a machine with no
GPU, `gdac init --virtual 16GiB` gives the scheduler a simulated card.
The shell commands still run. For an invited worker, run setup after
[`gdac network join`](/gdac/guides/add-a-worker/#using-two-physical-machines).
In either case, check the node before `gdac start`. A worker can take
queued jobs as soon as it comes online.

```sh
gdac runtime setup native
```

This checks the local execution path. It doesn't submit a job or
authorize a new way to run one. If you keep multiple deployments,
put `--dir NODE_DIR` after `native`, or set `GDAC_NODE_DIR`. Use the
**node directory** containing `config.json`. Run the command in a
local shell. The TUI and remote routing with `--via` are unavailable
for setup.

If the report says `bubblewrap`, you can [try a job](#test-the-workload)
without changing the configuration. Runtime selection happens before
user code runs. An error in a build script or a training command
won't cause GDAC to try the command again under a different backend.

Native and venv share the node's isolation settings. A venv also
needs [uv and a compatible interpreter](/gdac/book/setting-up-an-environment/).
Docker has its own engine and image requirements.

## If Bubblewrap is unavailable

Check the diagnostic before making any changes. A missing executable
and a host policy that prevents namespace creation need different fixes.
If your host permits Bubblewrap, check its installation first.

The administrator can allow GDAC to run each job under a separate
low-privilege Unix identity with Landlock restrictions. Use this option
only with trusted hosts, operators and code. Jobs share the node's
network. On [Landlock ABI 8](https://docs.kernel.org/userspace-api/landlock.html),
access to other services' filesystem sockets also depends on Unix
permissions.

### Prepare the node

1. Check that the provider allows a root-owned daemon to change user
   and group IDs. Setup and `gdacd` must run as root for this backend.
   The kernel must provide Landlock ABI 8 or later.
2. Reserve 1 to 4,096 consecutive user IDs and the matching group IDs,
   plus one separate group for reading inputs. Use numbers from 10000
   through 65533. Check for conflicts with logins, services, directory
   services and other deployments. Setup doesn't create accounts.
3. Use a dedicated, root-owned node path with no symlinks or untrusted
   writers. Give the read group search permission on the directories
   leading to the node and on the node directory itself. For example,
   if the node lives at `/srv/gdac/nodes/lab`, the group must be able
   to traverse `/srv`, `gdac`, `nodes` and `lab`. It doesn't need to
   list their contents. Keep client credentials and keys private.
   Check the path to `gdac` and `gdacd` as well. If you unpack them
   under `/root`, the job's UID may be unable to reach either program
   even when both files are executable. Install them in a directory
   the job identities can traverse. Leave `/root` private.

**Size the range for distinct jobs.** A job acquires its identity
during preparation. It keeps that identity even if an input check
subsequently fails or its environment is cleaned up. A range of 16 pairs
can serve at most 16 such jobs, even if they run one at a time. Setup
refuses to replace an existing range.

### Enable the Unix backend

For example, suppose the administrator has reserved **45101 through
45116** for the matching pairs and **45120** for the read group.
Use the values reserved on your machine.

```sh
gdac runtime setup native --allow-unix --uid-range 45101-45116 --read-gid 45120
gdac --json runtime setup native
```

Read the second report. `backend` tells you which implementation the
check selected. `unix_allowed` tells you whether the node permits the
alternative. A repeat check should report `changed: false`. Bubblewrap
takes precedence where available. Successful opt-in saves
`runtime-native.json` in the node directory. If the daemon was already
running, [restart it](/gdac/installation/#upgrade-a-network) during a
maintenance window. Repeating setup won't restart it for you.

Also read `unix_ipc` when the Unix backend is enabled.

| Value | What to expect when running under `unix-landlock` |
| --- | --- |
| `private-sockets` | The job can use private sockets. POSIX semaphores are unavailable. Python's `multiprocessing.Pool` and `SimpleQueue` can fail even when a child starts successfully. |
| `private-shm` | The attempt gets a private 64 MiB `/dev/shm`. Test the application's actual pool and batch size. |

Neither mode gives a job access to the host's shared `/dev/shm`.
An input may still be on a writable filesystem. The job's permissions
prevent it from writing to the input. Applications that insist on a
read-only mount flag may reject it.

## One dedicated NVIDIA GPU

This experimental path is for a **physical Worker** with exactly one
visible, full NVIDIA GPU. Use Native and one CUDA process. GPU jobs
using venv, shared cards, MIG and multiple GPUs fall outside this path.
See [the tests on rented containers](/gdac/transparency/#testing-on-rented-containers)
for what has run on actual hardware.

Enable the Unix backend first. Confirm that the report selects
`unix-landlock` and that the card is idle. On the worker itself, run

```sh
nvidia-smi --query-gpu=uuid,name,memory.used --format=csv
nvidia-smi --query-compute-apps=gpu_uuid,pid --format=csv
```

The first command should show one card with at most 64 MiB in use.
The second should show no compute processes. Keep other workloads off
this GPU. The local root administrator can now authorize the card.
Replace `GPU-UUID` with the full value from the first command, including
the `GPU-` prefix.

```sh
gdac runtime setup native --allow-unix-gpu GPU-UUID
gdac --json runtime setup native
```

Check `unix_gpu` against the card and read `unix_gpu_idle_mib`. GDAC
records that idle reading on the worker. It checks the device mapping,
compute processes and memory again before starting training and before
handing the card back. A missing reading or memory still above that
baseline can delay the next job. If the provider replaces the card,
GDAC won't transfer permission to the new UUID. Restart a running
daemon after changing the configuration.

Setup doesn't run CUDA. Try a small job before sending a dataset.
Here's a job file for a worker called `lab` with a working system
`python3` and a CUDA build of PyTorch.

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

Use `exec` in both `start` and `resume`. The shell then becomes the
Python process and keeps the PID that can read its own memory map.
Launching Python as a child gives it a different PID. Start with
`num_workers=0` for a PyTorch data loader.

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

## Python and input files

### Will a Python lockfile be enough?

The Unix backend builds a venv with `uv` in offline mode and a private
cache. A lockfile can identify the exact wheel you need without providing
the wheel itself. Try the real dependency set before moving the dataset.
If the system interpreter already has everything you need, you can use
Native and call `python3` directly.

### The daemon can read my files. Can the job?

A successful [package link](/gdac/book/working-with-packages/) tells
you the daemon could register a directory. The job can have a different
Unix identity. It needs search permission on each parent directory,
and read access to the input files. A readable dataset under a private
home directory may still be unreachable.

Enable the backend before transferring new managed copies. GDAC can
prepare those copies for the read group as they arrive. It leaves the
permissions of existing copies and linked directories alone.

Use a dedicated data directory the administrator has made accessible
to the read group. Keep private keys, other credentials and node state
out of that directory. Leave the permissions of home directories alone.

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
