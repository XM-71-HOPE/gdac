# GDAC operator guide

See the [project overview](README.md) for a short introduction and documentation links.

Check the [installed version](website/src/content/docs/installation.md#check-the-revision)
before using features marked **Beta 1**. The [release notes](RELEASE_NOTES.md)
cover the changes since Alpha 4 and the limits of the new Unix backend.

GDAC schedules GPU and CPU-only jobs on Linux GPU hosts. It can interrupt cooperative
training jobs, run higher-priority work and restore the original jobs in
order. A majority of voting members elects a scheduler. Executors keep local evidence
so that a new scheduler can reconcile work after a crash.

Start with [one virtual device](#run-a-private-development-node), the
[terminal dashboard](#interactive-dashboard) or a [multi-node setup](#deploy-multiple-nodes).
See [validation and limits](DEVELOPMENT.md), [design docs](docs/design/README.md) and
[contributing](CONTRIBUTING.md).

GDAC targets a small fleet with trusted voting hosts and mutually trusted job operators.
Read the [security policy](SECURITY.md) for examples of what each host
can access and how to report a suspected vulnerability privately.
Use disposable inputs for initial trials. Test the real checkpoint and
resume commands for each workload before relying on automated preemption.

## Install

[Install a DEB or RPM](website/src/content/docs/installation.md#install-a-deb-or-rpm)
for system-wide commands under `/usr/bin` and examples under
`/usr/share/doc/gdac/examples/`. For a private installation,
[verify and extract the archive](website/src/content/docs/installation.md#install-from-an-archive).
Keep `gdac` and `gdacd` together. Installation leaves the daemon stopped.
Run `gdac start` after a reboot.

On Linux with Go 1.26 or newer, run the following from the repository root.
`make install` puts both programs under `~/.local/bin` by default. Make sure
that directory is on your shell's `PATH`.

```sh
make install
gdac help
```

For a checkout-only build use `make build` and
`export PATH="$PWD/bin:$PATH"` in the current shell. The CLI locates
`gdacd` beside its own executable when you run `gdac start`.

## Upgrade a network

**Run one release across the whole network.** This includes Compute,
Voter, Worker and Entry nodes. Use the matching CLI. For development
builds, distribute the same build to every host. GDAC does not support
rolling upgrades. An older voter can discard publication reservations
or write job records that newer voters cannot read, even if it never
becomes leader.

1. Check the release notes for storage and credential changes. For
   [credentials older than v2](#deploy-multiple-nodes), follow the separate
   migration instructions. For a compatible upgrade, keep the existing
   node directories and credentials.
2. Schedule downtime and pause submissions. Let critical jobs and
   transfers finish if possible. Stopping a daemon can leave its jobs
   running. Save the job and request IDs of any outstanding operations.
3. Stop the old daemons on all hosts before starting any new ones.
   Replace both programs on each host. Keep an offline host disconnected
   until you can update it too. Check the paths with `command -v gdac gdacd`.
   An older user installation can take precedence over `/usr/bin`.
   From Alpha 4 onward, compare `gdac --version` and `gdacd --version`
   on each host. Both report local executables on disk.
4. Start the updated voting hosts to restore a majority, then start the
   remaining hosts. Check `gdac network list`, `gdac nodes` and
   `gdac jobs -a`. Allow time for fresh reports and reconcile pending
   operations before resuming submissions. Never submit a second copy of
   a job just because its status is unknown.

## Help and terminal reports

Use `gdac help` for the command index. Both `gdac help start` and
`gdac start --help` show the local startup options without starting a
daemon. The same help is available with `:help start` in the dashboard.

```sh
gdac status                          # Confirmed nodes, ready capacity and job counts
gdac status --shortstat              # One line for a quick check
gdac jobs                            # Open jobs, highest priority first
gdac jobs --state failed --since 24h # Failures in a rolling 24-hour window
gdac jobs -a --search "seed 17"      # Search IDs, names and descriptions
gdac jobs --closed -n 20             # Last 20 closures
gdac jobs -a -s                      # All jobs, one compact row each
gdac job 8e66baf5                    # One job by ID prefix or open name
gdac nodes                           # Roles, availability, GPUs, memory and running jobs
gdac nodes --role worker --state offline
gdac nodes --presence unconfirmed     # Registered, waiting for a fresh heartbeat
gdac nodes --presence online --readiness unavailable
gdac node inspect fedodesk           # Devices, assignments and node settings
gdac network list -s                 # Membership, including pending invitations
gdac --json status                   # Complete status snapshot, including history
```

Use `gdac network list` for enrollment. An `active` member can be offline.
Use `gdac nodes` for two independent checks.

- **Presence** covers every role. The control plane recently heard from an
  `online` node. An `unconfirmed` node still has a registration but lacks
  a fresh heartbeat in the current control store term. An `offline` node
  has no current registration. After a restart or election, wait for fresh
  reports before counting nodes. A client disconnect leaves the TUI on its
  last snapshot.
- **Resources** applies to registered compute nodes and workers. A node can
  be `online` and `unavailable` during a driver failure. Unconfirmed nodes
  also show unavailable resources. A `ready` node can still be busy. Use
  `gdac plan --live` for a specific scheduling preview.

The overview counts only confirmed online nodes and includes capacity only
from ready execution nodes. `Used` comes from the hardware sample. `Plan peak`
includes commitments to preempted jobs awaiting automatic recovery. A missed
heartbeat never releases a reservation. Heartbeats are recorded about every
two seconds and expire from the online count after four seconds. Keep voter
clocks synchronized. Registration cleanup may take longer.

For scripts, `gdac --json status` includes `health[NODE]` with `presence`,
optional `readiness` and optional `last_seen_at` (Unix milliseconds).
`gdac nodes -s` and `--state` retain the compact state. This shows
`offline` or `unconfirmed` first, otherwise the execution node's readiness
or `online` for other roles. Use `--presence online` to include all roles.
Follow the [network upgrade procedure](#upgrade-a-network) when updating
the CLI and daemons.

`gdac jobs` accepts `--open` (default), `--closed` or `--all`. Open jobs
include pauses and unconfirmed execution. Closed jobs include successes,
failures and cancellations. A terminal `--state` or a duration such as
`--since 30m` or `--since 7d` selects closed jobs. Time windows use the
recorded closure time. Older records with no timestamp remain visible in
`--closed` and `--all`, outside the rolling counts. Display times are local.

The default order puts open jobs first by priority then queue order,
followed by the latest closures. Use `--sort priority|submitted|closed`,
`--order asc|desc` and `-n COUNT` to change the order and limit. Sorting
by closure time selects closed jobs unless combined with `--all`.
`gdac --via A jobs --node B` queries A for jobs whose latest attempt
was assigned to B. `gdac status JOB` remains an alias for `gdac job JOB`.

`status`, `jobs`, `nodes`, `network list` and `template list` accept `-s` or `--short`
for compact output and `--shortstat` for counts. Choose one output format.
For scripts that previously read the table from `gdac status -s`, use
`gdac jobs -a -s`. The full `gdac --json status` snapshot is unchanged.
`gdac --json job JOB` and `gdac --json status JOB` retain the job fields
and include the same observed `state`, optional `node` and optional `reason`
as each row of `gdac --json jobs`. Check `state` for current status. A lost
Worker can leave a running phase in `attempts` while `state` is `unknown`.
`gdac --json nodes` returns a filtered array of node summaries.

Use `gdac --json --version` for the local client revision without a daemon.
Alpha 4 adds `version` alongside `revision` and `modified`. The local daemon
executable supports the same report with `gdacd --json --version`.
Run `gdacd --help` to see foreground startup options and node directory
selection. Help and version reports leave the node's state unchanged.

Diagnostics go to stderr. Request help explicitly for text usage. Use `--json` with
reports, job actions, node policy changes, membership listing, access
changes, removal, storage operations and template lists.
`gdac --json job export JOB NEW_DIR` returns `job_id` and `directory` after copying.
`logs` streams the original bytes. It rejects `--json`, as do interactive
editing, the TUI, template operations other than listing, local setup,
invitations, enrollment, recovery and offline revocation.

### Updating CLI scripts

Use top-level verbs for job control, for example `gdac pause train`.
Run `gdac help job` for output and publication commands. Use
`gdac help package`, `gdac help network`, `gdac help node` or
`gdac help template` for the other groups. The CLI and dashboard reject
retired spellings before execution. See the [migration table](docs/design/TERMINAL.md#自动化与迁移).
Move the old **global** node selector to `--via` and keep the target
filter after the command.

```sh
gdac --via desk jobs --node rent
gdac --via desk package list --node rent
gdac --via desk node inspect rent
gdac --via desk network list
```

With `--json`, a failure writes one object to stderr. Read `error.code`
for branching, `error.message` for the explanation and `error.request_id`
when present. For example, a duplicate job name can return

```json
{"error":{"code":"name_conflict","message":"job name already in use","request_id":"run-17"}}
```

`retired_syntax` includes a migration hint. `result_unknown` means a write
may have taken effect. Inspect state before retrying and keep the same
request ID and payload for deduplicated operations. Always check the exit
code. A failed `check` or `package verify` can still return a valid report
on stdout. Update the voting daemons for specific server-side error codes.
With older daemons the CLI falls back to HTTP categories such as `conflict`.

### Reading terminal reports

In the terminal, `gdac jobs` keeps rows together and lists reasons below
the table under **Diagnostics**. Match the job ID to the row above. Use
`gdac job JOB` to focus on one job, or `gdac plan --live` to compare
candidate nodes. Long reasons wrap within their column when space allows.
On wider screens, status, job and node reports put related sections side
by side. An acknowledgement such as `Requested pause for train` can still
show `State running` while the job is saving its checkpoint.

Set `NO_COLOR=1` for plain text with the same layout. GDAC adds no colors to
pipes, JSON, raw job logs or `template show` output.

## Simulate a scheduling round

Run either example without a GPU or a daemon. The simulation reads a
snapshot, prints a proposed plan and exits. It runs no commands, transfers no
files, and reserves no devices.

```sh
gdac plan examples/recovery.json
gdac plan --json examples/nested.json
```

In the first example, a 12 GiB training job can resume alongside a 4 GiB
inference job. A 16 GiB render must wait. In the second, try changing the
render priority from 6 to 5. The render can still outrank inference, but
training would gain an indirect wait for a job of equal priority.

The JSON input is a planner snapshot. Use bytes or integer quantities such as
`"12 GiB"`. Set `concurrent` to enable sharing and `backfill` to allow smaller
jobs past a busy queue head. The queue contains eligible jobs. Lower
`enqueue_seq` wins at equal priority. A missing `attempt` on an existing
allocation means it is waiting to resume. Set `held` to prevent an unresolved
claim from resuming or yielding. The snapshot carries resolved permissions
(`can_preempt`, `can_yield`), both false when omitted. Live job policy is
resolved before scheduling. Use `--json` for the full target graph and
attempt IDs. A simulated plan does not grant permission to start a process.

With a live deployment, use `gdac plan --live` to inspect the current
scheduling round. Save a snapshot to vary priorities or capacities offline.

```sh
gdac snapshot > round.json
gdac plan --json round.json
gdac snapshot | gdac plan -
```

A snapshot contains scheduler inputs and waiting reasons from one cluster
read. It omits command definitions and grants. It can include private hardware
details, job IDs and preparation errors. Treat it as private.

### Submit a shell script (Alpha 4)

For a one-off command that needs only system tools, pass a single script
argument after `--`. Repeat the same options and script when you submit.

```sh
gdac check --ram 1GiB -- 'pwd > outputs/where.txt'
gdac submit --ram 1GiB -- 'pwd > outputs/where.txt'
```

This CPU-only job records its working directory (`/job` on Alpha 4).
Single quotes keep the redirection on the execution node. GDAC supplies
a name unless you set `--name`. For project files and environments use a job file or
template with [resource overrides](website/src/content/docs/reference/job-file.md#resource-flags-alpha-4).

### Diagnose a queued job

Before submitting, run `gdac check FILE`. It considers only compute nodes
and workers with a confirmed online heartbeat and evaluates their capacity
as if idle. A busy 48 GiB GPU can fit a 32 GiB job. An offline 48 GiB GPU
cannot. Beta 1 also considers the last runtime report when it knows
which runtime the job needs. This check does not probe the node, verify
file contents, prepare an environment, transfer files, run commands or
reserve resources. Candidates can change before dispatch.

| Exit | Meaning |
| --- | --- |
| 0 | At least one node fits with local inputs (`ready`) or with permitted transfers (`transferable`). |
| 1 | No node fits. This includes an empty set of confirmed online execution nodes. |
| 2 | Invalid job or options, a request failure, or no match with at least one unresolved check (`unknown`). |

Older clients exited 0 after printing any completed check. Update scripts
that assume this behavior. Keep stdout on negative checks. A completed
report is available even on exit 1 or an inconclusive placement check.
Invalid requests may produce only a diagnostic.

```sh
gdac check job.toml --auto-transfer
gdac --json check job.toml --auto-transfer --details
```

With `--auto-transfer` or TOML `auto_transfer = true`, local compatible
versions still win. Each missing input, including the environment package,
needs a compatible online source and permission from the destination
and package. A dry run grants no permission to a later submission.
Choose only one of `--exclusive` and `--exclusive-node` on check or submit.

`--json` or redirection preserves the node-to-message map. Add `--details`
to request JSON with `nodes[ID].result`, `code`, `reason` and, after an idle
hardware match, `inputs[ALIAS]`. Each input records `name`, `constraint`,
`code` and, when resolved, `version` and `source`. Input codes are `local`,
`transfer`, `missing_local`, `destination_disabled`, `package_disabled` and
`no_source`. The environment alias is `gdac-environment`. Treat a `blocked`
node with `code=missing_inputs` as ineligible even if some inputs have
sources. Use the codes in scripts and keep the reason for people.

| Node result | Possible node codes |
| --- | --- |
| `ready` | `local` |
| `transferable` | `transfer` |
| `blocked` | `node_id`, `node_label`, `ram`, `vram`, `no_gpu`, `gpu_match`, `gpu_set`, `hardware`, `missing_inputs`, `cpu_disabled` (Alpha 3) |
| `blocked` (Beta 1) | `gpu_start_missing`, `gpu_reference`, `gpu_node`, `gpu_missing`, `runtime_unavailable` |
| `unknown` | `resource_unavailable`, `gpu_unverified`, `gpu_start_pending` (Beta 1) |

For `runtime_unavailable`, inspect the node's latest runtime report.
After fixing the host, run `gdac runtime check NAME` on that machine.
A queued job can proceed when the next report reaches the scheduler.
The name may be unknown until the node reads an environment package.

For a resume, check the original environment too. A node reporting
`available (unix)` can accept new Native jobs while a paused job
[waits for Bubblewrap](website/src/content/docs/guides/runtime-setup.md#waiting-for-the-original-backend).
Restore the original backend and refresh the affected runtime on that node.

After submitting, use `gdac job JOB` for one job or `gdac plan --live` for
the whole queue. When no placement is possible, look for the reason next
to each node. For example, a job requesting 32 GiB per GPU might see
`desk: requires 32 GiB VRAM per GPU, largest GPU has 16 GiB` and
`rental: missing data/tiles >=1.1.0, <2.0.0`. Waiting for other jobs to
finish would not resolve either constraint. If the static checks pass,
`waiting for preparation report` means the node has yet to report an
environment instance or a more specific problem. Once prepared, the
planner checks current commitments, queue order and preemption rules.

### Compare runs on the same cards (Beta 1)

If the first run is still open, you can refer to it by name. Use its
ID or a unique ID prefix after it closes. For example, if the first
job is called `baseline`, run these commands while it is open.

```sh
gdac --json check candidate.toml --gpu-same-as baseline --details
gdac submit candidate.toml --gpu-same-as baseline --require baseline:success
```

Until the first job starts, the check can exit 2 with
`gpu_start_pending`. You can still queue the second job. GDAC saves
the referenced ID at submission and waits for a confirmed start before
preparing the follower or transferring its inputs. A job cancelled
before starting leaves no placement to follow (`gpu_start_missing`).

The second run requests its own memory on the original node and **all**
the original GPUs. It can omit the count. The success requirement is
optional. Without it both jobs can run together if they fit. To keep
a job's own placement across resumes, submit it with `--gpu-same-as self`.
Pausing still gives up its reservation. See the [job file reference](website/src/content/docs/reference/job-file.md#following-a-job).

## Run a private development node

Use Linux with `openat2`, unprivileged user namespaces, Bubblewrap (`bwrap`)
and `/bin/sh`. Pick a **new** directory for the deployment. The virtual device
is a scheduling budget for testing. Commands still run on the host CPU.

```sh
export GDAC_ROOT="$HOME/gdac-demo"
gdac init --virtual 16GiB
gdac start
gdac status
gdac nodes
```

Wait for `gdac nodes` to show `ready` before checking the job. On a fresh
start, the daemon can accept requests before its first resource sample.
If `check` exits 2 with `stale resource sample`, check readiness again.

```sh
gdac check examples/job.toml
gdac submit examples/job.toml --name demo
gdac job demo
```

Save the full ID printed by `submit`. While the example is running,
try `gdac pause demo`, wait for `paused` and run `gdac resume demo`.
The resumed attempt can read the original output. Use the ID from
`gdac jobs --closed` after the job closes. The output lives under
`$GDAC_ROOT/nodes/local/work/outputs/FULL_ID`.

Use `gdac stop` to shut down the daemon. Its log is in the node directory
as `daemon.log`. For foreground use, run `gdacd` instead of `gdac start`
and stop with Ctrl+C. Restart manually. Stopping GDAC leaves running jobs
alone. Use `gdac cancel JOB` for a cooperative stop or `gdac kill JOB` for
a forced stop. A suspended job may need to resume before cancellation.

| Location | Default | Explicit selection |
| --- | --- | --- |
| Deployment root | `~/.gdac` | `GDAC_ROOT` or `gdac init --dir ROOT` |
| Device client credentials and templates | `$GDAC_ROOT/client` | `GDAC_HOME` or `gdac --dir CLIENT_DIR status` |
| Local node files | `$GDAC_ROOT/nodes/ID` for a single host | `GDAC_NODE_DIR` or `gdacd --dir NODE_DIR` |

One-off flags do not update your shell. Use the same `GDAC_ROOT` in
subsequent terminals. For multi-node trees,
select the directory explicitly with `gdac start --dir NODE_DIR` and
`gdac stop --dir NODE_DIR`. Each node keeps its own packages in `packages/`
and its environments, journals and job outputs under `work/`.

The default loopback deployment uses ports 9870–9872. The new directory
contains administrator credentials in `client/`, private node credentials
under `nodes/` and signing keys under `offline/`. Store the initial
`recovery.code` separately in a secure location. Exclude all these files
from source control and job inputs. Protect the whole directory as an
administrator secret. See [device access](#device-access-and-recovery).
For physical NVIDIA GPUs, omit `--virtual` at initialization and check
`nvidia-smi` on the host. The default physical node disallows sharing.
To allow sharing, set `hardware.concurrent` to true in its configuration
before startup. Set `hardware.backfill` separately to let smaller jobs
bypass a busy queue head. Use `gdac --json status` to see physical UUIDs
and detected model names. To manage only particular devices, set
`hardware.gpus` to an array of objects containing `uuid`, `name` and
optional `labels`. Physical capacity and model still come from the driver.
An explicit subset must be present in full.

### Host RAM inside containers

Starting with **Beta 1**, `gdac node inspect NODE` reports the RAM budget visible
to `gdacd`. The total is capped by the smallest visible memory limit. Free
space is also bounded by the remaining bytes at each level. A sibling
container using a shared parent can reduce this space. **Used RAM** is the
part of the budget currently unavailable, including charged page cache.

GDAC follows the mounted cgroup v2 hierarchy or the v1 memory controller
on legacy and hybrid systems. It ignores `memory.high` as a capacity
limit. With no controller or no finite limits, the host readings apply.
Virtual nodes keep their configured budgets.

If memory cannot be verified, check the daemon's view of
`/proc/self/cgroup` and `/proc/self/mountinfo` and its read access to the
controller files. The next sample retries automatically. Hidden ancestors
and limits imposed separately inside a Runtime can still reduce available
memory. See the [accounting rules](docs/design/SCHEDULER.md#容器内的可用内存).

`gdac job JOB` reports the current attempt's proportional set size (PSS).
Each shared page contributes only the process's share. The figure can
differ from the node's **Used RAM**, which also includes unrelated work
and memory charged to the container.

For `gdac --json job JOB` and the rows in `gdac --json jobs`, read
`measured.ram_status` before interpreting the byte count.

| Status | Reported value |
| --- | --- |
| `complete` | `ram` is the observed PSS, which can be zero. |
| `partial` | `ram_lower_bound` counts only the processes GDAC could measure. |
| `unknown` | Neither RAM field is available. |

A job without a live attempt can omit `measured`. A container may deny
access to `/proc/PID/smaps_rollup` while still reporting GPU memory.
Keep missing values distinct from zero. The scheduler retains the job's
reservation and leaves unaccounted usage in the node total.

## Edit a compute node

Use **Nodes → Enter** in the dashboard or run the following commands with
operator credentials. Replace `local` with an online `compute` or `worker`
node ID. The global `--via` flag selects a voter or an Entry relay.

```sh
gdac node inspect local
gdac node sharing local on
gdac node backfill local off
gdac node auto-transfer local off
gdac node labels local "training,local"
gdac node max-cpu-only-jobs local 1
gdac node max-parallel-preparations local 1
gdac node preparation-lookahead local 1
gdac node auto-gc local on
gdac node instance-retention local 7d
```

For example, `gdac --via home node backfill rental on` changes the worker
named `rental` through the trusted host `home`. The `voter` and `entry`
roles have no compute settings. A voter can process this request and an
entry can relay it to a voter. If the ID is also a setting name, use
`gdac node sharing -- labels on` to enable sharing on the node named
`labels`. An ambiguous order is rejected before applying settings.

Each field override persists in replicated state across restarts. Fields
without overrides keep their local configuration. Older daemons can discard
overrides when writing state. [Upgrade the network together](#upgrade-a-network).

- **Sharing** allows concurrent jobs subject to capacity and exclusivity.
  GDAC refuses to disable it while existing allocations need concurrency.
- **Backfill** lets smaller runnable jobs pass a waiting job.
- **Auto-transfer** allows the node to receive new automatic package copies.
  Jobs still need `--auto-transfer`. Copies already underway continue.
- **Labels** replaces the node label list. Pass `""` to clear it. GDAC
  protects labels needed by assigned or paused jobs. GPU labels, device
  selection and node identity remain in the deployment configuration.

The last five commands show the defaults. Set the CPU-only limit to zero
to stop accepting new CPU-only jobs. GDAC rejects a change that would
break an existing allocation or prevent a paused job from returning.
See [preparation and retention](#environment-and-retention) for the other
four settings.

## From preprocessing to training

The examples below use the current source tree. Update the CLI and all
daemons together before using these features. Earlier versions can lose
fields in the replicated record. Use a fresh [private development
node](#run-a-private-development-node) for this exercise. Stop after
`gdac nodes` shows `ready` and leave the daemon running.

Run these commands from the repository root. Start with the **consumer**
to see how GDAC handles a package that has yet to be created.

```sh
gdac check examples/use-tokens.toml --details
gdac submit examples/use-tokens.toml
gdac submit examples/tokenize.toml
```

The first command exits 1 on a fresh network. Submission still works. The
[consumer](examples/use-tokens.toml) waits for `demo/tokens@1.0.0`. The
[producer](examples/tokenize.toml) writes three words under
`outputs/tokens/` and publishes that directory. When the consumer succeeds,
`gdac logs CONSUMER_ID` prints `3`. Use the IDs printed by the two submits.
The consumer requests GPU capacity to demonstrate placement. Both examples
run ordinary shell commands.

### Request CPU-only execution

Omit the entire `[requires.gpu]` table. Always specify positive host RAM.
An empty GPU table, zero GPU count, GPU preference or GPU-exclusive flag
on a CPU-only job is an error. For exclusive use of the entire host, set
`exclusive = "node"` under `[requires]`.

Compute and Worker hosts with GPUs each accept one CPU-only job by
default. Linux schedules the threads. A GPU job's data loader uses no
CPU-only slot. With sharing enabled and enough RAM, a CPU-only job can
run alongside a GPU-exclusive job. Host exclusivity and disabled sharing
still prevent concurrency. Under memory pressure, normal priority and
preemption rules apply across both kinds of jobs.

A job can only prepare where its inputs are available. Constrain
`requires.node.id` to keep preprocessing on a specific machine. Enable
`--auto-transfer` on the consumer if you want GDAC to copy the result
to another eligible machine. The usual transfer policy still applies.

### Publish a directory

Add the following table to the producer. Alternatively add
`--publish demo/tokens@1.0.0=tokens` to `submit` or `check`. Repeat the
flag to add distinct targets. Each path names a subdirectory of
`outputs/` and must be relative, with no dot components or symlinks.

```toml
[publish]
"demo/tokens@1.0.0" = "tokens"
```

Submission reserves all declared versions together. A conflict rejects
the entire submission. A check reserves nothing. A consumer can name the
version immediately. Until publication, a reservation cannot supply any
files. Look for `expected_from` in the consumer's `check --details` report.
A version range can still match an older, available version.

GDAC scans each directory after the job and its required completion command
succeed and resources are released. The first replica refers to that
output in place. The node stores a manifest and the catalog records the
digest. On a Worker, declaring the target authorizes the first valid
manifest for that job, directory and version. Keep each
[package manifest within 128 MiB](#package-manifest-size). Trust the execution host
to produce the intended content. A voter validates the manifest and fixes
the digest, but cannot tell whether the computation was correct. Remote
`import` and `link` retain their normal confirmation requirements.

Inspect the producer with `gdac job PRODUCER_ID`. Failed or cancelled jobs
release their reservations. A successful job can have both published and
failed outputs. Consumers can use each published version immediately.
A failed publication retains its reservation until you retry successfully
or abandon it. Neither action reruns the job or deletes its output.

```sh
gdac job retry-publish PRODUCER_ID demo/tokens@1.0.0
gdac job abandon-publish PRODUCER_ID demo/tokens@1.0.0
```

Choose one action for a failed target. Abandoning it lets a different job
claim that version. A published version remains immutable. To publish a
different directory from an already successful job, use
`gdac job publish JOB SUBDIR NAME@VERSION`. Use `gdac package unlink` on
the producing node to unregister an output reference while keeping the
files. To keep a separate managed copy, transfer it to another node.

### Export files to the client

```sh
gdac job export PRODUCER_ID ./producer-copy --path tokens
gdac package export demo/tokens@1.0.0 ./package-copy
```

These commands require Operator access and a new destination directory.
Both accept `--path SUBDIR` to copy just one directory. Omit it for the
whole tree. For a package, add `--node NODE` to choose a specific online
replica. The client connects directly to the source and checks the files
against the manifest before publishing the local directory. Existing
destinations are never overwritten. Older scripts can keep using
`gdac fetch JOB NEW_DIR` for the complete output tree.

## Work with packages

Paths belong to the host named by `--node`. Where the target is optional,
omitting it selects the configured default voting host for local file
operations. For a voting target, an explicit `--via` must match it.
For a [Worker or Entry](#manage-packages-on-a-worker-or-entry), select
the serving voter with `--via` and the storage host with `--node`.
Catalog queries can go through any voter or an Entry relay.

Entry storage starts with `v0.1.0-alpha.2`. An Entry on `v0.1.0-alpha.1`
can relay requests but cannot store packages. [Upgrade the network
together](#upgrade-a-network). Allow a few seconds for the previous
session to expire after restarting an Entry.

### Package manifest size

Alpha 3 sets a **128 MiB budget per package manifest**.
This is the size of the file list encoded as JSON, including relative
paths, file sizes, digests and directory entries. A single 40 GiB weight
file can have a tiny manifest. A collection of small images can exceed
the budget just because there are so many paths.

Keep each manifest at or below 134,217,728 bytes for registration,
publication and transfer. If a directory exceeds that limit, split it
into smaller packages, for example by season or dataset partition.
The original files stay in place. A failed publication keeps its
reservation. You can publish smaller subdirectories under separate
names, then [abandon the failed target](#publish-a-directory). Update
consumers that still require the old name.

### Choose a package version

Alpha 1 and Alpha 2 require three numeric components such as `1.3.0`.
In Alpha 3 you can also register an exact prerelease such as
`datasets/books@1.3.0-alpha.10`. A registration or publication needs an
exact version. Build metadata (`+build`) is unsupported.

A data or environment input can request `1.*.0-alpha.*`. Each `*`
matches one entire field. Given `1.3.0-alpha.2` and `1.3.0-alpha.10`,
this picks the latter. `x` has no special meaning. Use `1.*.*` for
releases only. A range such as `>=1.2.0-alpha.2, <2.0.0` selects
releases in range and qualifying prereleases of `1.2.0` only. Use
patterns alone, outside comparisons. Quote them in the shell.
See [the selection rules](website/src/content/docs/reference/job-file.md#prereleases-and-patterns-alpha-3).

### Check and limit storage

In Alpha 3, an Operator or Admin can measure any online
node. Check the target before requesting a large copy.

```sh
gdac node storage local
gdac --json --via desk node storage rental
```

A usage report reads the node on demand. `used_bytes` counts regular
file lengths in the package and work trees once per inode, including
partial transfers, outputs, environments, logs and the node's uv cache.
An in-place publication doesn't duplicate the payload. External links,
the inbox, manifests, control state and external caches are excluded.
A filesystem can use different amounts of physical space for sparse,
compressed or shared files. `filesystem_available_bytes` covers the
package volume. Treat a failed query as unknown.

If `breakdown_bytes.other` grows after a run, check what the application
writes to `tmp/`. Native and venv jobs also use it as `HOME`, so library
caches can end up there. In Alpha 3 these files can remain on disk after
release. `gdac node gc` manages environment instances and skips session
directories.

**Alpha 4 and later** clean up each attempt's `tmp/` in
the background. The node waits until no command can still run for that
attempt and GDAC has recorded a confirmed release. This can happen
while the job is paused. The node keeps `outputs/` and logs. Pinning an
environment or disabling `auto_gc` has no effect on this cleanup. After
an upgrade, the node leaves older directories alone if it has no record
of which attempt owns them.

If you need space for another transfer, check storage again.
`released: true` alone doesn't tell you how many bytes are free.

To set a soft limit on `local`, run `gdac node storage-limit local 200GiB`.
Use `unlimited` to return to the default. A positive whole byte
count or a binary unit such as `GiB` is accepted. `limit_bytes` is
`null` when unlimited. `available_bytes` is the smaller of filesystem
availability and the remaining budget, floored at zero.

If GDAC is using 190 GiB, the limit above leaves 10 GiB of budget.
An import or incoming transfer needing another 20 GiB fails with
`storage_limit_exceeded`. Even after a successful request, run
`gdac --json package inspect NAME@VERSION` and check `error_code`
for the matching transfer ID. The same check applies to automatic copies.
A link leaves the files in place. Checkpointing, environment preparation
and other job writes can continue past the limit. A check or scheduling
plan reserves no disk space. Reaching the limit never triggers automatic
deletion of outputs or package replicas.

### Register a dataset where it already lives

Both `link` and `import` read from an approved directory on the target
node. Use `link` for a dataset you can keep unchanged.
GDAC reads it to build a manifest and leaves the files in place. Use
`import` for a separate managed copy. Both commands reject symbolic links.

On a fresh [private node](#run-a-private-development-node), the default
root is the node's `inbox`. If the books are already there, you can
register them directly.

```sh
gdac package link "$GDAC_ROOT/nodes/local/inbox/books" datasets/books@1.4.0
gdac package verify datasets/books@1.4.0
gdac package list
```

If your books already live in `/data/books`, you can leave them there.
Each node has its own list of approved directories, called **package
roots**. A root covers the directory itself and its descendants. Giving
GDAC access to `/data/books` leaves `/data/books-old` outside that root.
Grant access only to the directories you intend to share. Adding a root
doesn't change Unix file permissions.

If a program reports `Permission denied` after registration, check which
operation failed. The daemon reads a directory to register it. The
runtime must also make the files readable by the job. Check the input
alias, the execution node and the permissions along the path. A script
that changes into an input directory may be trying to **write** there.
Direct its output to `"$GDAC_OUTPUTS"`. A successful `gdac check`
doesn't run the script to test its access.

#### Check a target node

Alpha 3 supports a read-only query. Check `gdac help node`
for `roots` first. Alpha 1 and Alpha 2 use the
[local configuration](#alpha-1-and-alpha-2) below.

```sh
gdac node roots list --node desk
gdac --json --via desk node roots list --node book
```

The second query uses the voting host `desk` to locate `book`. Your
Operator or Admin client must also be able to reach `book` directly.
The JSON result identifies the target in `node` and lists each directory's
`path` and `source` in `roots`. A successful response with `"roots": []`
means the node has no approved source directories. A failed query leaves
that question open. Check the connection, permissions and installed version.

#### Change the local list

Run edits in a shell on the target host with access to its node directory.
Use the directory of the running node for `NODE_DIR`. If you have one
local node, you can omit the trailing `--dir NODE_DIR`. The change takes
effect immediately. To approve an existing directory on `desk`, run

```sh
gdac node roots add /data/books --dir NODE_DIR
gdac node roots list --node desk
```

You can now use `gdac package link /data/books datasets/books@1.4.0`
on `desk`. Adding a root alone leaves the package catalog unchanged.
GDAC rejects symbolic links and protects its private state directories.

To withdraw access, keep the node and a voting majority online.
`gdac node roots remove /data/books --dir NODE_DIR` **takes effect
immediately if no link depends on it**. Otherwise the command lists
the affected links and leaves the root in place. For example, if
`/data` and `/data/books` are both approved, removing `/data` keeps
the books accessible. A link to `/data/images` would lose access.

Add `--force` to the removal command only when you intend to block new
reads through the affected links. The records and original files remain.
Open files and existing mounts can still be in use. Imported copies and
published job outputs are unaffected. After adding the root back, run
`gdac package verify REF --node NODE` for each affected link.

You can also remove the default inbox. An empty list survives a restart.
When upgrading, the initial list includes the inbox and eligible legacy
`link_roots`. After the first edit, use the roots commands to maintain it.

#### Alpha 1 and Alpha 2

On these releases, check the top-level `link_roots` array on the target
host in the node's `NODE_DIR/config.json`. The inbox is always allowed,
even when the array is absent. Keep the full configuration private.

If you administer the host and want to allow this dataset, add
`"/data/books"` to that array, preserving existing entries and other
settings. Keep credentials outside approved directories.
The daemon reads this setting at startup. After restarting it, run
`gdac package link /data/books datasets/books@1.4.0` for this example
instead of the inbox command above.

Keep the directory approved while you depend on the link. Removing a
root leaves the original files on disk.

### Verify a package

`gdac package verify` exits 0 on success and 1 on failure. A failed content check
marks the replica invalid. With `--json` or redirected stdout, the replica
record still includes the `invalid` reason. Diagnostics go to stderr. A
request error such as an unknown version can fail without a replica record.
After restoring the original contents, rerun `package verify` to clear the flag.

Add a package requirement to a job and refer to `inputs/books` in its commands.

```toml
[requires.package]
books = { name = "datasets/books", version = ">=1.2.0, <2.0.0" }
```

### Transfer and clean up replicas

Use `gdac package transfer datasets/books@1.4.0 --to NODE` for an explicit
transfer. GDAC chooses the source. There is no `--from` option.
In the JSON reply, check `error` first and then `done`. An existing replica
can return `done=true` with an empty ID. Only pending transfers need polling
by ID in `gdac package list`. In `gdac --via desk package list --node rent`, the
first node serves the request and the second filters replicas and transfers.
Omit the second option to see the entire catalog.

`gdac package pin datasets/books@1.4.0 --node desk` protects that replica from
ordinary cleanup. Use `gdac package unpin datasets/books@1.4.0 --node desk` to
remove the protection.
`gdac submit job.toml --auto-transfer` allows the scheduler to fill a missing
input on an otherwise idle node. Use `gdac package allow-auto datasets/books@1.4.0 false`
to disable automatic transfer of all versions of the package. Preview cleanup
with `gdac package prune --node NODE --auto --unused-for 7d`. Applying the preview
requires repeating the selection with `--apply`. Combining `--apply` with
`--dry-run` is an error. Cleanup can target any storage node.
For ordinary `rm` and `prune` GDAC must verify and protect a managed
copy on another online voting host. Copies on Workers, Entries and
writable links cannot satisfy this condition.

To remove one managed replica, preview it with
`gdac package prune datasets/books@1.4.0 --node desk`. Then run
`gdac package rm datasets/books@1.4.0 --node desk` to apply the same
protection checks to that one copy. The target is required. Missing or
protected copies return a nonzero exit code. For an external link,
`gdac package unlink datasets/books@1.4.0 --node desk` removes the
registration and keeps the external files.

### Forget a broken replica

Use `package forget` when a managed copy has disappeared or failed a
manifest check. An Operator can preview and apply a sweep on one online
node, or name a single version. A named request applies immediately unless
you add `--dry-run`.

```sh
gdac package forget --broken --node rental
gdac package forget --broken --node rental --apply
gdac package forget datasets/books@1.4.0 --node rental
```

Each invocation checks the files again. Only `missing` and `corrupted`
qualify. A failed read, an inaccessible store or an offline node cannot
establish damage. The catalog reports the last known `integrity` separately
from `availability`. Use `package verify` after repairing a copy to clear an
old diagnostic. Pinned, in-use, linked and transferring copies are protected.

**The files stay on disk.** Only the replica registration is removed.
`package inspect` keeps the version and digest even with no replicas.
Restoring the same version requires the same contents. A later transfer
can use another verified source. To reclaim disk space on a healthy node,
use `package rm` or `package prune`.

For scripts, `--json` returns an array. Check `forgotten` on each row
(absent means false). `bytes` is zero. A sweep can skip protected rows.
It commits each change separately, so check `package list` after an
interruption. A named apply fails if the replica is missing from the
catalog or ineligible.

### Manage packages on a Worker or Entry

Suppose the dataset is on a laptop named `book`. You want to use its
disk without giving it a vote or asking it to run jobs. With
`v0.1.0-alpha.2` or later, enroll it as an Entry. The same commands work
on a Worker such as `rental`. On `v0.1.0-alpha.1`, for example, an
Operator can import a directory under an approved link root with
`gdac --via desk package import /data/books datasets/books@1.4.0 --node rental`.

Use an Operator or Admin client on a machine you trust. The voter `desk`
checks the client's access. The laptop's node identity grants no client
write access. Even with local client access set to `none`, its daemon can
carry out authorized transfers.

Keep `book` online. In this example `/approved/books` is an absolute path
under a [package root](#check-a-target-node) on `book`.

```sh
gdac --via desk package import /approved/books datasets/books@1.4.0 --node book
gdac package verify datasets/books@1.4.0 --node book
gdac package transfer datasets/books@1.4.0 --to desk
gdac package list datasets/books@1.4.0
```

When publishing a new version from a Worker or Entry, `package import`
and `package link` first show the node, version, byte count and full manifest digest. Compare
the digest with a trusted reference. Press `y` to approve or Enter to cancel.
The dashboard command bar offers the same choice. GDAC rescans the directory
on approval. A change to the manifest stops publication. For an existing
version, GDAC requires its recorded digest and skips the prompt.

For automation, supply `--expected-digest "$DIGEST"` with the trusted
64-character lowercase hex digest of the **package manifest**. Without it,
a new version in `--json` mode returns a nonzero exit and
`error.code = publication_confirmation_required` on stderr. The preview is
in `error.details` with `node`, `ref`, `size` in bytes and `digest`. No version
is published. Never feed the remote host's report straight back as approval.

If the dataset is already on `desk`, request a copy in the other direction
with `gdac package transfer datasets/books@1.4.0 --to book`. Passing
`--via book` selects an API relay. It doesn't put a copy on the laptop.

With `--auto-transfer`, an online Entry can supply a valid replica to a
compute node or Worker. It never receives automatic copies for a job.
Going offline leaves the registration intact. If the laptop is the only
source, the job may wait until it returns. To keep working while the
laptop sleeps, confirm the copy on `desk` before disconnecting it.

After the transfer to `desk` completes, preview removal on `book`. The
second preview below covers automatic replicas on a Worker. The third
covers unused environment instances on that Worker and keeps job outputs.

```sh
gdac package prune datasets/books@1.4.0 --node book
gdac package prune --node rental --auto --unused-for 7d
gdac node gc rental
```

Add `--apply` to a selected preview to run its checks again and clean up.
Both roles support `verify`, `pin`, `unpin`, `rm`, `prune`, `unlink` and
`forget`. Only voting hosts and Workers support `node gc`.

Each Worker or Entry handles one local storage request at a time. A
reported file operation failure has code `worker_storage_failed` or
`entry_storage_failed` respectively. A lost reply can leave the result
unknown. An authorized deletion may still finish. Check the catalog
before retrying. If the node restarts during deletion, check the affected
replica with `gdac package verify REF --node NODE`. GDAC never replays
the old delete.

## Interactive dashboard

Run `gdac tui` with Viewer access or higher to start in Jobs, or use
`gdac tui --overview` to open the resource monitor directly. For a phone
with SSH access, use an interactive terminal on the client host. The
dashboard refreshes once per second. A disconnected banner marks the last
snapshot. If the voter denies access, GDAC clears the network snapshot,
dismisses old command output and shows **Access denied**. An in-flight
command can still take effect, but its output is discarded. The dashboard
never schedules work locally.

The header identifies the current scheduler. Jobs opens on the live queue.
The counts above the divider cover all jobs closed in the last 24 hours,
independent of the current filter. Filter changes affect only this dashboard
session. They never dismiss results for another user.

If there are no open jobs, press `a` to include closed jobs. If a search or
filter hides all results, press `/` to edit the search or `f` to adjust filters.
On an empty Jobs or Templates page, `n` creates a draft. Viewers can create
local templates but cannot submit jobs.

| Key | Action |
| --- | --- |
| 1 / 2 / 3 / 4 | Open Jobs, Nodes, Overview or Templates |
| H or Shift+Tab | Go to the previous tab, wrapping from Jobs to Templates |
| L or Tab | Go to the next tab, wrapping from Templates to Jobs |
| o | Open Overview or return to the last list |
| g / n / a | In desktop Overview, focus GPUs, Nodes or Allocations |
| Enter | Open the selected job or node menu, preview a template, or expand and restore the focused Overview panel |
| ↑ / ↓ or k / j | Move the selection or scroll Overview |
| l / → | Inspect the selected job or node. Press l again to close |
| h / ← / Esc | Close details or return from Overview. Esc restores an expanded panel first |
| K / J | Select the previous or next field in job or node details. In JSON, scroll one line |
| Space | Expand the selected field in place or fold it back to one row |
| u / d | Scroll the expanded value, details or JSON by one line, or page through Overview |
| PgUp / PgDn / Home / End | Page or jump within the expanded value, details, JSON or Overview |
| : | Open the GDAC command line or return to a command running in the background |
| v | Toggle the detail summary and JSON. The JSON can include full commands and environment settings |
| f | In Jobs, filter by scope, state, node or time and choose the sort order. Use ↑/↓ to move, ←/→ to change, e for a custom duration on Closed in, r to reset, Enter to apply or Esc to discard |
| a | In Jobs, switch between open and all jobs. This clears state and time restrictions and keeps the node and text filters |
| / | Search job names, IDs and descriptions. Ctrl+U then Enter clears it |
| n | In Jobs, open a new job in your editor. In Templates, create a named template |
| s | In Jobs, submit a TOML path or @template. In a job preview, submit the displayed draft |
| p / r | Pause or resume the selected job |
| + | Enter a new priority, including min or max |
| c | Request cancellation after typing yes |
| Esc | Dismiss a prompt |
| q / Ctrl+C | Quit from the dashboard without stopping the daemon. In menus, q backs out and Ctrl+C quits |

In **Beta 1**, open details with `l` to read a long **Reason** or
**Description**. Select the row with
uppercase `J` or `K` and press Space. The label stays visible while you
scroll. For example, **3–8/12** means lines 3 through 8 of 12 are visible.
Press Space to return to the same row. Moving to another field with `J` or
`K` also folds the value. Lowercase `j` and `k` switch jobs or nodes.
The **Auto-transfer** field was called **Auto-copy** in Alpha 4. The
job and node settings still control the same transfer permissions.

In a text field, use ← and → to move by character, Home and End to jump,
Backspace and Delete to erase on either side, and Ctrl+U to clear the field.
Ctrl+A and Ctrl+E also jump to the start and end. Enter applies the edit.
Esc discards it and keeps the previous value.

### Create a job in your editor

Press `n` in Jobs, type `:new` in the dashboard, or run `gdac new` from
your shell. GDAC opens a private copy of the [annotated job file](cmd/gdac/job.toml)
in the editor on the machine running the client. For SSH this is the host
where you started GDAC. The first nonempty setting wins, in order of
`GDAC_EDITOR`, `VISUAL`, `EDITOR`, then `vi`. Quoted arguments work without shell
expansion. Graphical editors need a wait flag, for example
`export GDAC_EDITOR="code --wait"`.

Fill in `name` and `start` and adjust the resource requests. The starter
requests one GPU with 8 GiB of VRAM and 8 GiB of host RAM. Its example
commands are comments. Save the file and exit the editor to validate the
draft locally. The preview shows parsed fields. Node availability and
network-wide name checks still depend on the server.

| Key | Job preview |
| --- | --- |
| e | Reopen the draft, including edits that failed validation |
| s | Submit this job |
| t | Save as a new local template without submitting |
| Esc | Discard the draft in the dashboard |

If validation or submission fails, GDAC shows the reason and keeps your
draft. Press `e` to edit it again, then `s` to submit the corrected version.
In the dashboard, scroll with ↑/↓ to read a long error. At the CLI prompt,
press Enter after each response and use `q` to discard. A nonzero editor
exit rejects that edit. Check the job list after a lost connection before
submitting an edited copy.

```sh
gdac new
gdac new examples/job.toml
gdac new @train
gdac new --from 8e66baf5
```

A file or template supplies a starting copy. Edits to this copy leave
the source intact. From **Job actions**, **Run again** opens a preview,
**Duplicate and edit** opens the editor, and **Save as template** stores
the definition locally. Reusing a job preserves the current priority
and resolved dependency IDs. It starts a fresh job with its own outputs.
Choose another name if the original is still open.

### Run CLI commands in the dashboard

Press `:` on any tab, then type a command and press Enter. The leading
`gdac` is optional. Try `:help`, `:status`, `:plan --live` or
`:priority train 20`. Use quotes for spaces, as in
`:check "experiments/test run.toml"`. The command line accepts single
quotes, double quotes and backslash escapes. It does not invoke a shell,
expand variables or run pipelines.

In Alpha 4, `:check --ram 1GiB -- 'pwd > outputs/where.txt'` checks a
script without running it. With `:submit`, the execution node's shell
handles the redirection. The dashboard omits these inline scripts from
its command history and result headings. A submitted job retains the
script in its definition.

Use ↑ and ↓ to recall up to 50 commands from this session. History stays
in memory. Scroll the result with ↑/↓ or PgUp/PgDn. Press `e` to edit the
command, `:` for another command or Esc to return. While a command is
running, Esc hides it and `:` brings it back. It continues running while
hidden. The dashboard displays up to 64 KiB per result. For longer logs,
use **View logs** or the standalone CLI.

Press Tab in the command bar to complete a command or subcommand.
Client commands inherit the dashboard's client directory and API endpoint.
Local commands such as `start` and `stop` use their usual node directories.
Supply their own `--dir` when working with a different deployment. Commands
that cancel jobs, stop services, retire nodes or apply cleanup require
confirmation. Nested `tui` and `plan -` are unavailable.

Run `gdac network recover` and `gdac network revoke` in a separate shell. Help stays
available in the dashboard. The command bar keeps up to 50 entries in
memory for this session, including failed commands such as `:network recover`.
Use a private file or stdin for the recovery code. Revocation uses the
signing host's local deployment root, which may belong to a different
network from the dashboard.

### Action menus

Action menus overlay the live list and inspector. Each row explains the
current setting or the effect of an action. On narrow screens, the
description appears below the list for the selected row. Input hints
appear while editing. Esc returns to the previous view.

Press Enter in **Node actions** to switch a setting, or
choose **Labels** to edit a comma-separated list. Ctrl+U clears the input.
Press Enter to save or Esc to discard. See [node settings](#edit-a-compute-node).

**Job actions** stays attached to the original job ID when the list
reorders. Use the arrow keys or j/k and press Enter to choose. Changing
**Priority** accepts an integer, `min` or `max`. Enter on **Can preempt**
or **Preemptible** toggles that permission immediately. The first lets a
job interrupt other jobs. The second lets it yield when both interrupt
and resume commands are available.

In **Job actions**, press `d` or choose **Description** to open the local
editor. Review the text and press `s` to save, `e` to keep editing or Esc to
discard. To read the description, open details with `l`, select **Description**
(**Desc** on narrow screens) below **Reason** and press Space. **Not set**
indicates an empty description. Press `a` in Jobs to include closed jobs.
Viewers can read descriptions in the same way.
See [job descriptions](#job-descriptions) for the CLI equivalents.

The menu also supports pause, resume, rename, retrying rejected preparation
and retrying a failed cancellation. Selecting an unavailable action explains
why it is disabled. Type `yes` to cancel or retry cancellation. **Force stop**
requires `kill` and can lose progress. Esc dismisses a prompt without sending it.

**View logs** opens the most recent attempt's main command. Use ←/→ to
switch commands across attempts, including interrupts and hooks. Scroll
with ↑/↓ or PgUp/PgDn, press `r` to refresh and use `[` or `]` for the
previous or next 64 KiB chunk. Esc returns to the menu.

**Dispatch** shows how much of the ready fleet GDAC assigned to running
jobs over the last 60 seconds. The title shows the observed window while
the client warms up. GPU time counts each card once even if several jobs
share it. For example, keeping four of five cards assigned for a minute
gives 240 assigned GPU-seconds out of 300, or 80%. VRAM and host RAM use
running jobs' memory claims divided by capacity, weighted by time. Each
successful poll supplies the state for the next interval. Disconnection
or a gap over four seconds restarts the estimate. A short job can fall
between polls.

**Memory** sums capacity across ready compute nodes in GiB. **Used** is the
hardware observation, including activity outside GDAC. **Plan peak** is a
scheduler preview that may include future starts and recoveries. The
allocation list shows each job's claim, including suspended claims that
can share capacity across time. A dash marks unavailable readings. Simulated
cards have budgets without hardware measurements. If any reading is missing,
the corresponding fleet aggregate is also unknown. Each GPU trend keeps up
to 60 distinct samples while the client is open.

In desktop Overview, the resource summary and table headings stay in
place. Each table scrolls independently. A range such as **1–5 / 24**
on the bottom border counts visible rows. Press **g**, then **End**, to
see the last cards without losing the nodes and allocations. Press **Enter**
for a larger view. A single GPU gets a detailed chart when space permits.

GPU numbers start at **0** on each node, in the order reported to GDAC.
The **#** column is local to that node's registered devices. If only a
subset of the host's GPUs is registered, these numbers can differ from
`nvidia-smi`. Inspect the node to check the UUID. A job sees its own
device order through `CUDA_VISIBLE_DEVICES`.

The ticks around **GiB** mark the memory
columns. In the GPU and node tables, **VRAM** and **RAM** show observed
usage. In **Allocations** those columns show each job's claim. **Busy**
and load history show reported GPU utilization.
A single simulated device plots the scheduler's planned VRAM
share instead, labeled **Planned VRAM**. A simulated device in the
multi-card table has no measured load history.

The minimum terminal size is 24 columns by 12 rows. Overview switches to
stacked sections below 78 columns or 20 rows. Below 79 columns the inspector
fills the list area. Column positions depend on terminal width. GDAC
keeps the terminal background, including any transparency. Only local
highlights use a background color. Set `NO_COLOR=1` to disable colors.

## Deploy multiple nodes

**Use a new deployment root for credential format v2.** Old deployments
issued control credentials to entries and shared an operator identity.
The daemon refuses legacy credentials. Updating the executable alone cannot
withdraw previously distributed keys. Keep the old network isolated, drain
its work using the old tools, preserve outputs, then initialize a new
network and re-enroll devices. There is no automatic history migration.

A device has a service role and an independent client access level. Only
the two voting roles hold control-store credentials.

| Role | Runs jobs | Votes and can lead | Typical host |
| --- | --- | --- | --- |
| `compute` (init default) | Yes | Yes | Trusted workstation |
| `worker` | Yes | No | Rented GPU or a contributor's server |
| `voter` | No | Yes | Trusted always-on server without a GPU |
| `entry` (invite default) | No | No | Laptop, API relay or package storage (since `v0.1.0-alpha.2`) |

**Treat the administrators of every voting host as administrators of
the entire network.** They control the replicated state and can bypass
application-level access checks. GDAC tolerates crashes and partitions.
It cannot protect the network from a malicious voting host. A stable
machine with a GPU can still be a worker if you only trust it with its
assigned work. A device administrator also controls its client key.
For example, give a student's laptop `entry` and `viewer`. It can inspect
jobs, but a modified client still cannot submit work. Granting that same
laptop a voting role would put the whole network in its trust boundary.

A majority requires `floor(voters / 2) + 1` votes. With a home `compute`
and one rented `worker`, the home machine alone has 1/1 votes. A disconnected
worker retains its unresolved jobs and reservations. Other jobs can run at
home. If home goes offline, already approved execution can continue but new
commands, including completion hooks, need a majority. Adding a second voter
requires 2/2 votes. Three voters tolerate losing one.

Replace the example IPs with addresses on your private network. Keep clocks
synchronized. Allow TCP 9870 for client requests, relay connections,
Worker and Entry polling and file transfers among participating devices. Restrict
control ports 9871 and 9872 to the voting hosts. To change the service role,
retire the identity and enroll a new ID. To change client access, use
`gdac network access`.

### Device access and recovery

Each invitation installs both a node certificate and a separate device
client certificate. The network checks the client's current access on each
request. A machine can vote with `none` or administer the network as an
`entry`. No extra client key transfer is required.

| Access | Capabilities added |
| --- | --- |
| `none` (invite default) | No ordinary client requests. The daemon can still perform its service role. |
| `viewer` | Inspect status, jobs, nodes, membership, plans and the package catalog. Use the TUI. |
| `operator` | Run and control jobs, read logs and outputs, manage packages and edit compute settings. |
| `admin` | Invite and remove devices and set access on any active device. |

The first bootstrap voter starts as Admin. To give an enrolled device
read-only access, then allow job management, run these commands as Admin.

```sh
gdac network access book viewer
gdac network list
gdac network access book operator
```

Use `gdac network access book none` to withdraw client access. The daemon keeps its
role. A demoted or removed Admin's unclaimed invitations are cancelled.
Other Admins have the same authority as the founder. All Operators must
trust one another. A Viewer can see descriptions and scheduling metadata.
The server redacts job scripts and link paths for Viewers. Keep secrets
out of task metadata. A role change cannot recall data already received,
stop an ongoing command or secure a compromised voting host.

If all Admins are unavailable, run the following on a remaining active
member with a valid device client key and access to a voting majority.

```sh
gdac network recover --file /secure/current.code --out /secure/next.code
```

Omit `--file` to read the current code from standard input. Use a fresh
output path. The CLI saves a new private code before sending the request.
One transaction makes this device an Admin and replaces the old code's
digest. Existing Admins keep their access. Keep both files if the response
is lost. A successful rotation invalidates the old code even if an old
file remains. Store the current code separately from device credentials.
Recovery cannot replace a lost voting majority or a lost signing authority.

### Add a node to a running network

Choose a reachable hostname or IP for each device. GDAC relies on the
system resolver and your network routes. It does not scan, broadcast,
provide DNS or traverse NAT. All participating machines need routes to
the services they use, including direct package transfers. Use a stable
hostname when DHCP can change an address. Supply a bare host without a
scheme, brackets, port or path. Set the base port separately with `--port`.

For a single machine, `gdac init` defaults to `127.0.0.1`. For multiple
hosts, set `--my-host` when creating the network. Replace the example
names with names resolvable from your machines. On the first host, use
a fresh root and run the following.

```sh
gdac init --id home --my-host home.lab.example
gdac start
gdac network invite --id rental --role worker
```

This creates a private `rental.invite` file in the current directory.
Choose another new file with `--out FILE`. The Admin chooses the ID, role,
access, port and lifetime. The joining device supplies its own address.

`gdac network create` is an alias for `gdac init`. Any Admin can request
an invitation. Use `gdac network invite --dir ROOT ...` for a custom deployment
root or `gdac --dir CLIENT_DIR network invite ...` for a device client. Signing
requires a live majority and a reachable voting host with the network's
signing authority available. The API does not return the signing keys.
With the issuer offline, a majority can still schedule work and change
access. Keep the signing voter reachable through redemption. It signs the endpoint
certificates after the majority records the joining device's host.
If the signer is temporarily unavailable, restore it and retry before expiry.

```sh
# A laptop for observation. Its default role is entry.
gdac network invite --id book --access viewer --out book.invite
# Only for a host trusted with the whole control plane.
gdac network invite --id nas --role voter --trust-voter --out nas.invite
```

For `compute` and `voter`, confirm trust when prompted or pass
`--trust-voter` explicitly. In the TUI, include `--trust-voter` and type
`trust` after checking the target and its network authority.
Keep the root private and send only the matching
invitation file over a trusted channel. Whoever redeems it first receives
the requested service role and client access. Its default lifetime is
30 minutes. Set `--ttl 10m` to shorten it. The legacy `--entry-only` flag
is equivalent to `--role entry`. Choose one spelling. Use `--virtual 16GiB`
with `compute` or `worker` for a simulated GPU. To bootstrap a network on a
machine without compute capacity, use `gdac init --role voter`.

**If saving the invitation fails**, retry before expiry from the same
Admin client directory with the original options, including the TTL.
Choose a fresh `--out` path if the earlier file exists. The CLI reserves
the output filename before contacting the signer. A missing parent directory
or existing file leaves the device ID available.

The client directory must be writable. Keep its private
`.invite-ID.pending` file until delivery succeeds. It lets the signer
return the original invitation after a lost reply or interrupted write.
The expiry stays fixed. A successful save removes the retry key.
Claimed, cancelled and retired identities cannot be reissued this way.
Update the signing daemon before using the new client for invitations.
Older v2 signers may reject the retry field.

On the worker, with a fresh root, run the following.

```sh
gdac network join rental.invite --my-host rental.lab.example
```

Beta 1 checks Native, venv and Docker automatically at startup. To test
the worker before copying data, use `gdac runtime check --all` on the
worker as the daemon account. To refresh one result while running,
use `gdac runtime check venv`. Other clients can read the latest report
with `gdac node inspect NODE`. A failed probe keeps new jobs that need
that runtime off the node. It doesn't stop running commands.

If Bubblewrap can't run, read the [Unix execution guide](website/src/content/docs/guides/runtime-setup.md)
before enabling `gdac node allow-unsandboxed on`. The setting is local,
requires root and takes effect on startup. It applies to every eligible
job on this machine. Keep it off for untrusted users or code. Protect
external paths with Unix permissions and require jobs to respect the
devices listed in `CUDA_VISIBLE_DEVICES`. A CPU job may still be able
to open a GPU device. Earlier lab settings grant no permission.

Once you're ready for the worker to accept jobs, run `gdac start`.

Use `gdac init --join --my-host rental.lab.example` to preconfigure an
empty root instead. In that case, `gdac network join rental.invite` suffices.
The first accepted claim fixes the host. Retries reuse the saved proof
and host. A plain `gdac init` creates a separate deployment. Join refuses to merge
deployments or replace existing history. After an interrupted claim, retry
with the same directory and invitation before expiry. Delete the private
invitation after enrollment. The new host receives its own credentials.
Run the following on the administrator host or any device with Viewer access.

```sh
gdac network list
gdac status
```

**If the initial addresses are unreachable**, use an alternate route to
a voting host already named in the invitation. For example, on the joining
device, try the following instead of the first join command.

```sh
gdac network join rental.invite --my-host rental.lab.example --try-connect 10.0.0.11
```

This tries the supplied host first using the invitation's ports, original
TLS names and voter IDs. When unavailable it tries the recorded addresses.
An explicit denial stops the request. The hint is temporary. Normal service
still requires the published addresses to work.

GDAC keeps hostnames in membership and certificates. At startup, the local
host must resolve to an address the machine can bind. The daemon listens on
one resolved address. After its local IP changes, fix name resolution and
restart that daemon manually. Other devices resolve the name on new
connections. Voting peers also check the connection source against the
peer certificate. If a majority cannot reconnect, restore reachability of
the original names or IPs. Do not initialize a replacement network over
existing state. Changing the registered host itself is not supported yet.

After a [coordinated upgrade](#upgrade-a-network), you can issue hostless
invitations. Existing v2 directories and pre-addressed
invitations still work. The legacy `init --host` alias and `network invite --host`
option remain available. With a pre-addressed invitation omit `--my-host`
at join time.

A `compute` or `voter` joins as a learner and votes after promotion.
Finish one membership change before starting the next. The CLI remembers
trusted control endpoints and active entries after `status` or `network list`.
Refresh each device client before retiring its only known endpoint.

To use `book` as a relay, first run `gdac network list` with a reachable voter
and a writable client directory. Later, `gdac --via book status` can
use the saved entry address even if the client can no longer reach any
voter directly. The entry needs a route to a known voter. The client
verifies both identities, and the voter checks the original client's
access inside the TLS tunnel. Relay selection is explicit. Node-local
operations such as reading logs still require the destination host.

An Entry can also [store packages](#manage-packages-on-a-worker-or-entry)
as of `v0.1.0-alpha.2`. Its administrators can read data you send there.
Transferring files requires connectivity between the storage hosts.

A `worker` polls trusted endpoints for preparation requests, granted
commands and authorized transfers. Use
`gdac package transfer REF --to rental` on a trusted endpoint or submit with
`--auto-transfer`. Operator logs and output downloads contact the worker
directly. To [manage the Worker's packages](#manage-packages-on-a-worker-or-entry),
send the request through a voter. The Worker polls for operations scoped to
its own session. It cannot approve publication or act as a protected keeper.

Workers still need to be trusted with the environments they prepare, data
they receive, execution of assigned commands and accuracy of reports. Keep
each worker's original node directory for reconciliation. A missing host
or lost disk cannot prove that a running job stopped.

Before retiring a worker, finish its jobs and transfers, fetch any outputs
and preserve needed packages. Use `gdac network leave` on the running worker or
`gdac network remove rental` from an Admin device. Keep a majority online until
`gdac network list` reports `removed`. Use `network remove` to withdraw an unused
invitation or an abandoned learner too. Retired node IDs stay reserved.
Retirement leaves files on disk and does not revoke certificates.
Follow the separate revocation procedure below when withdrawing trust.

### Forget a permanently lost node

A disconnect leaves the job unresolved and its reservation intact. If the
machine can return, let GDAC reconcile it. If it is permanently lost, an
Admin can explicitly abandon reconciliation for that node.

```sh
gdac nodes --presence offline
gdac network forget rental
gdac network list
```

Type `forget` to confirm. Scripts must supply `--yes`. The TUI command bar
still prompts when given that flag. The node must be an active member whose
registration has expired. `unconfirmed` and `unavailable` are insufficient.
This applies to all four roles, requires the original voting majority and
protects the last Admin and voter. For a voter, keep the majority online
until `network list` reports `removed`. Its ID remains reserved.
`gdac --json network list` retains `forgotten_at` in Unix milliseconds.
If the request returns `result_unknown`, check this field after connectivity
and quorum return. A timeout alone cannot tell you whether the change took
effect. A forgotten device needs a new ID and invitation to join again.

**The old process may still run.** This operation cannot stop a machine,
erase its files or revoke certificates. Confirm that it is safe for
downstream jobs to start and for any external writes to continue.

- Unresolved jobs assigned to the host close as `failed` with
  `problem = node_forgotten`, including suspended jobs tied to that host.
  `:closed` dependencies can proceed. `:success` stays blocked. GDAC
  neither redispatches those jobs nor starts new hooks for them.
- Earlier results and timestamps remain intact. An attempt marked
  `forgotten` is no longer tracked for reconciliation. Its `released` flag
  still reflects actual observations.
- GDAC drops the host's reservations and replica records, preserves package
  versions and reports unfinished transfers involving that node as failed.
  Repeating `network forget` on the same forgotten ID is safe.

### Bootstrap a complete topology

For an offline bootstrap, create a new directory from a machine list.

```json
[
  {"id":"a", "host":"10.0.0.11", "port":9870},
  {"id":"b", "host":"10.0.0.12", "port":9870},
  {"id":"c", "host":"10.0.0.13", "port":9870}
]
```

Save the list in `machines.json`, then run
`gdac init --dir ./deployment --topology machines.json`. Distribute
only the matching `nodes/ID` directory to each machine. Start
`gdacd --dir /path/to/ID` on each machine. Use each device's own
`nodes/ID/client/` directory with `GDAC_HOME`. The root `client/` is a
copy of the first voter's Admin identity. Other devices default to
`none`, or set `"access":"viewer"` in the topology. Use
`gdac --dir ./deployment/client status` on the initial Admin host.
Protect the original tree and keep `offline/` detached when no invitations
need issuing or redeeming. To sign invitations, use the layout described below.
Set `"role":"worker"`, `"role":"voter"` or `"role":"entry"` per host as
needed. A topology needs at least one voting member. Older lists with
`"entry_only":true` still work. Later additions can use invitations.

By default, status, checks and job actions try another endpoint after
a connection failure before transmission. After an uncertain write, check
the result before retrying with the original request ID. Use
`--via ID` to pin a specific endpoint. Operations on local replicas keep
their original target on error.

### Signing authority and revocation

The first deployment stores its signing keys, public certificate archive,
encrypted invitation receipts and revocation lists under `ROOT/offline/`. Keep a protected backup current
after each change. An active voter running from `ROOT/nodes/ID` can sign
invitations while that directory is available. The daemon checks both
authority certificates against this network. Granting Admin access or
running `gdac network recover` never copies the signing keys.

To move issuance, stop issuing invitations and changing revocation lists.
Take the old issuer offline or detach its signing directory. Securely move
the complete, current `offline/` directory to the root of **one** remaining
trusted voter of the same network. Keep the keys private. Do not operate
independent copies of the archive. Leave the old device's client keys,
service credentials and database behind. This is a manual transfer. If the
signing authority is permanently lost, ordinary scheduling and access
changes can continue with a majority, but new certificates require a new
network.

Use `gdac network remove NODE` for membership retirement. For certificate
revocation, run `gdac network revoke NODE` on the current signing host (or use
`gdac network revoke --dir ./deployment NODE`). This local operation requires
custody of the authority keys. It revokes the device's service and client
certificates, plus the control certificate for a voting member. Distribute
`offline/control/revoked.der` to voters as `control/revoked.der`. Distribute
`offline/api/revoked.der` to every remaining node as `api/revoked.der`
and each device client as `revoked.der`.
Restart the remaining daemons manually
to close existing connections. Verify quorum before removing any voter.
Revocation cannot recover data already copied or revoke a command grant
already delivered. Certificates issued at initialization last one year.

## Environment and retention

Each command starts via `/bin/sh -c` in the job's working directory. Invoke
`bash train.sh` if a file needs Bash. Treat `inputs/ALIAS` as read-only.
On the Unix backend, linked files retain the access rights of the original.
The writable `outputs/` survives suspension, cancellation and
environment cleanup. Use `tmp/` for per-attempt coordination. GDAC sets
`GDAC_JOB_ID`, `GDAC_NODE_ID`, `GDAC_ATTEMPT_ID`, `GDAC_JOB_DIR`,
`GDAC_INPUTS`, `GDAC_TMP`, `GDAC_OUTPUTS` and `CUDA_VISIBLE_DEVICES`.
Interrupt commands also get `GDAC_INTERRUPT_REASON`.

Alpha 4 starts commands in `/job`. When adapting a script, use relative
paths from the working directory. If it changes directories, use the
[absolute paths supplied by GDAC](website/src/content/docs/reference/job-file.md#paths-and-variables).
For example, after `cd inputs/code`, save checkpoints under
`"$GDAC_OUTPUTS"`. A later hook starts again in `"$GDAC_JOB_DIR"`.

Native jobs use system programs from the mounted Linux userspace. To use a
private Python environment, install uv and system Python 3 on the node,
then add the following tables to a job.

```toml
[environment]
runtime = "venv"

[environment.config]
manager = "uv"
dependencies = ["numpy==2.2.6"]
```

Alternatively set `project = "code"` instead of `dependencies` to use a
locked uv project from `inputs/code`. For a reusable environment, package a
directory with `gdac.toml` at the root, import it as `envs/train@1.0.0`
and set `environment = "envs/train@1.0.0"` at the top of the job.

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

Set `python = "3.12"` under `[environment.config]` or the package's
`[config]` to select an installed `/usr/bin/python3.12`. Without this
setting, GDAC uses `/usr/bin/python3`. An unavailable interpreter fails
preparation on that node. The adapter never downloads Python.

The default venv is private and writable. Packages installed by a command
persist across attempts of that job. If several jobs need the same
dependencies and none will modify them, give each job this table in place
of the top-level `environment` string.

```toml
[environment]
package = "envs/train@1.0.0"
writable = false
```

The node can reuse one read-only venv when the resolved definition, build
tools and input digests match. Each job keeps its own instance reference,
outputs and scratch space. A package can itself require read-only use.
Resuming a job requires its original instance and locked inputs. If the
instance is missing, correct the cause and submit a new job.

**Preparation limits.** Each node first considers the jobs it could place
together if their environments were ready. By default it prepares one at
a time and may prepare one extra waiting job. Six jobs needing the same
whole GPU therefore start with one candidate and at most one spare.
Set `preparation-lookahead` to 0 to remove the spare, or change
`max-parallel-preparations` to build more than one environment at a time.
Preparation may download dependencies on several eligible nodes.
The [Unix backend](website/src/content/docs/guides/runtime-setup.md)
uses a private uv cache. Preparation reserves no GPU.
The scheduler checks placement again before dispatch.

**Retention.** Automatic cleanup is on by default. For a used instance,
the seven-day clock starts when the node first confirms that the instance
can be removed. The node records this time on disk and checks eligibility
again before deletion. An unused instance permanently superseded by
another assignment can be collected immediately. Paused, preempted,
unresolved and pinned instances remain protected.

```sh
gdac node gc local
gdac node gc local --pin INSTANCE_ID
gdac node gc local --unpin INSTANCE_ID
gdac node gc local --apply
```

The first command previews manual cleanup. Use the instance ID it reports.
Pin an instance to retain it and unpin it when ready. Manual `--apply`
removes eligible instances without waiting for the automatic retention
period. The last reference releases a shared venv. Outputs, package
directories, uv caches and base images remain in place.

The Docker adapter is experimental. Set `runtime = "docker"` and specify
`image` in `[environment.config]`. It needs a working Docker CLI and
engine, GPU support for physical cards, and an image with a shell, sleep
and ln. Use the static build from `make build` for a different container
userspace. A preserved container requires
unchanged device and input bindings on resume.

## Reuse a job and follow its progress

Templates are local TOML files in the client directory, for example
`$GDAC_HOME/templates/train.toml` when `GDAC_HOME` is set. The default
directory is `$GDAC_ROOT/client/templates`. Local template operations
can run without a daemon. Copying a network job with `gdac template save`
or `gdac new --from` requires Operator access or higher. Viewer snapshots
hide the commands needed to run that job.

```sh
gdac template new train
gdac template edit train
gdac template list
gdac template show train
gdac template copy train baseline
gdac template save 8e66baf5 historical
gdac template rm baseline
```

In **4 Templates**, press `n` to create, `e` to edit the selected file,
`y` to copy, `d` to remove with confirmation, or `r` to refresh.
Enter opens a job preview. Pressing `e` **inside the preview** edits
only that job draft. The dashboard also accepts `:new @train` and
`:template edit train` using the current client directory.

A template edit saves the validated TOML on clean editor exit, including
your comments and formatting. It never submits a job. A new template
cannot replace an existing one. GDAC checks for intervening edits
before changing a template. The size limit is 256 KiB.

Run `gdac check @train`,
then `gdac submit @train` or enter `@train` at the dashboard submission prompt.
Each submission snapshots a new job. To retry an uncertain submission,
reuse the original ID and parameters, for example
`gdac --request-id run-17 submit @train`. Reusing the ID for a different
action or payload fails. Explicit request IDs apply to job submission
(including `new`), job edits and controls, and `node SETTING NODE VALUE` changes.
Storage operations such as `package pin`, network administration and read-only
commands reject explicit request IDs.

Each job gets a permanent, random 32-digit hexadecimal ID. The table displays
a unique prefix. Use the full ID for scripts and historical records.
Older `job-N` IDs keep working. `--name` overrides the TOML name for one
submission or supplies a missing name. Names are case-sensitive and unique
among open jobs in the network, including paused and preempted jobs.
Success, failure and cancellation release the name. Historical jobs retain
their display names and remain accessible by ID.

```sh
gdac submit @train --name cqa
gdac priority cqa 10
gdac preemptible cqa false
gdac can-preempt cqa false
gdac submit evaluate.toml --require cqa:success
gdac rename cqa cqa-first
```

Use an open name, a full ID, or an unambiguous ID prefix in job commands.
If a name overlaps another ID prefix, use `@name` for the job name or
quote `'#prefix'` to select by ID. In the file position, `@train` still
means a template. Dependencies bind to permanent IDs at submission, so
renaming or reusing a name leaves existing dependencies unchanged.

Use `gdac logs ID` to inspect the main command. Before running
`gdac job export ID ./results-1`, check `gdac --json job ID`. The job
must have started and closed. The last attempt must show `released: true`
without an `uncertain` reason. If the job still has an `allocation`, wait
for the scheduler to remove it. This can take another update.

Priority can be `min`, an integer, or `max`. Ties keep their original
enqueue order. A higher priority can interrupt only jobs with a lower
priority, both stop and resume commands, and permission to yield. The
incoming job also needs permission to preempt. GDAC prefers a free fit.
`--exclusive` requests the selected GPUs exclusively. Use `--exclusive-node`
for the entire machine. See [GPU requests](docs/design/SCHEDULER.md) for model, label,
count and named-card matching.

Multiple `--require` conditions must all hold. An omitted event means
`closed`, including failure and cancellation. Use `start` after actual
launch, `success` for successful completion including foreground finalize,
or `--when cqa:running` for a live check at first launch only. A dependency
does not copy outputs to another node.

Write a short UTF-8 message (up to 256 bytes) to `$GDAC_PROGRESS` from a
running job. The terminal displays it as an observation. Even a message
of 100% does not close the job. Use `gdac job export` after closure and release.
GDAC verifies the output tree before publishing it under a new local name.
The parent directory must exist. Symlinks and special files are rejected.

### Job descriptions

Use the optional top-level `description` field to record the purpose of a
run, the hypothesis under test or which checkpoint to compare. For example,
the beginning of a job or template can look like this.

```toml
name = "cqa-seed17"
description = """
Compare the CQA baseline with GQA.
Keep the token budget fixed, seed 17."""
```

```sh
gdac check @train --description "Baseline, seed 17"
gdac submit @train --name cqa --description "Baseline, seed 17"
gdac job cqa
gdac describe cqa "Baseline, seed 17, rerun after data fix"
gdac describe cqa                   # Review a plain text edit in the local editor
gdac jobs --all --search "seed 17"
gdac describe cqa ""                # Clear the description
```

`--description` overrides the text for one check or submission. The source
template stays unchanged. With no text argument, `gdac describe JOB` opens
a private plain text copy. Save and exit the editor, then confirm with `s`.
An empty edit previews a clear operation. The dashboard also accepts
`:describe JOB`. A pending editor targets the original job ID even if the
job is renamed. A new edit replaces the entire description. Concurrent edits
are applied in server order.

Descriptions accept at most 4096 UTF-8 bytes, including line breaks (LF)
and tabs. They remain searchable after closure. Once finalization or failure
handling begins, the description is read-only. Viewers can see this text,
so keep secrets out of it. GDAC omits it from worker assignments, scheduler
snapshots and command environments. Empty descriptions are omitted from
`spec.description` in JSON.

Existing jobs without a description still work after a
[coordinated upgrade](#upgrade-a-network). See the
[terminal design guide](docs/design/TERMINAL.md) for the UI
conventions.

## Failure handling

- A job blocked on failed preparations lists the affected nodes. Repair the
  cause, then use `gdac retry JOB`. Unconfirmed launches retain their claim.
- A successful `gdac pause JOB` acknowledges the request. GDAC sets no
  time limit on the interrupt script. For a pause or preemption, the
  script must wait for a recoverable state before returning success.
  GDAC also waits for the original execution unit to exit and verifies
  release. In Alpha 3, independent work may start on a spare
  GPU during a preemption if it fits before and after the handoff and
  respects existing promises. Check the latest attempt's `stops`, `main` and `released` in
  `gdac --json job JOB`. A client timeout leaves the outcome unconfirmed.
- Use `gdac retry-cancel JOB` only after an explicit cancellation failure
  with the main command confirmed running.
- `on_failure` runs at most once for the reported failure. Its own failure
  is recorded separately. A failed foreground `finalize` fails the job.
  For independent retries, make uploading a separate job depending on
  training success.
- Preserve the node's private state and manually restart a crashed daemon.
  Do not launch another copy of a job whose execution is unknown. If a
  watcher and its evidence are both lost, this release conservatively
  retains the reservation. Inspect the original machine before intervening.
