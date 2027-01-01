---
title: Command reference
description: Look up GDAC commands, choose a node, check exit codes and update older scripts.
prev: false
next: false
---

In GDAC, job actions come first, as in `gdac pause train`.
To work with a node, network, package or template, name it before
the action, as in `gdac package transfer`. Ask for help with the
full command path.

```sh
gdac help
gdac help pause
gdac help package
gdac help package transfer
```

You can also append `--help` to a command. In the dashboard, type
`:help package transfer`. Use `gdac --version` to check the
[client revision](/gdac/installation/#check-the-revision).
See [commands added in Alpha 3](#added-in-alpha-3) for package roots, job
outputs, node storage and environment settings. In Beta 1 you can also
[check the runtime locally](#added-in-beta-1).

On Alpha 4, `gdacd --help` explains how to run a node in the foreground
and how it finds its directory. `gdac --version` identifies the local
client. `gdacd --version` identifies the local daemon executable. Neither
command needs a running network. For scripts use `gdac --json --version`
or `gdacd --json --version` to read `version`, `revision` and `modified`.

## Start locally

| Command | Purpose |
| --- | --- |
| `gdac init` | Create a private network. For the [first job](/gdac/your-first-job/), use `--virtual 16GiB`. |
| `gdac start` | Start the local daemon in the background. |
| `gdac stop` | Stop the local daemon. Running jobs can continue. |
| `gdac tui` | Open the [terminal dashboard](/gdac/guides/dashboard/). Add `--overview` to start with GPU and memory usage. |
| `gdac help` | List commands or look up a command path. |

## Find a job

| Command | What you get |
| --- | --- |
| `gdac status` | Fleet capacity and job counts. |
| `gdac jobs` | The open queue. Add `-a` for history or `--state failed --since 24h` for recent failures. |
| `gdac job JOB` | The observed state, attempts and any reason for waiting. |
| `gdac logs JOB` | Output from the latest main command by default. |
| `gdac fetch JOB NEW_DIR` | Copy all outputs. On Alpha 3 and later, this is a compatibility alias for [`gdac job export`](#reuse-a-jobs-outputs). |

Use the full job ID, a unique ID prefix or an open job's name. To disambiguate,
use `@train` for a name or `'#8e66'` for an ID prefix. Keep the quotes so the
shell passes the `#`. Use the ID after the job closes. Reading logs and
exporting outputs require Operator or Admin access.

## Plan and submit

| Command | Purpose |
| --- | --- |
| `gdac new` | Edit and preview a job before submitting. |
| `gdac check FILE` | Check whether an online node could fit the job at idle capacity. Alpha 4 also accepts an inline shell command. |
| `gdac submit FILE` | Put a job in the queue. Keep the returned ID. Alpha 4 also accepts an inline shell command. |
| `gdac plan --live` | Preview a scheduling round. Use `gdac plan FILE` for an offline snapshot. |
| `gdac snapshot` | Write the current scheduler input as JSON. |

Both `check` and `submit` accept `@TEMPLATE` in place of a file.
For example, `gdac check train.toml --auto-transfer` considers possible
package sources. Use the same option on submission to allow the transfer.
You can also set `auto_transfer = true` in the job file.

To queue an evaluation after a successful run, use
`gdac submit evaluate.toml --require train:success` while `train` is open.
Omitting `:success` defaults to `closed`, which includes failure and
cancellation. A dependency controls ordering. Arrange access to the
training outputs separately.

### Submit a script (Alpha 4)

To see where a job starts, ask it to write its working directory to
a file. You can do this without creating a TOML file.

```sh
gdac check --ram 1GiB -- 'pwd > outputs/where.txt'
gdac submit --ram 1GiB -- 'pwd > outputs/where.txt'
```

Pass **one argument** after `--`. The outer quotes keep your terminal
from redirecting the output of `gdac` itself. The execution node runs
the script through `/bin/sh -c`, just as it runs `commands.start`.
For example, write `-- 'python3 -V'`. Passing `python3` and `-V` as
two arguments is an error.

After the job succeeds and releases its resources, use its ID to
[export the file](#reuse-a-jobs-outputs). It contains the job's working
directory on the node. On Alpha 4 you'll see `/job`, even if you
submitted from your project directory on the same machine.
For example, `-- 'python train.py'` sends just those two words. GDAC
doesn't upload `train.py` or activate your local virtual environment.
Use a [job file](/gdac/reference/job-file/) or template to declare
project code, datasets or an environment.

Scripts need `--ram`. Add `--vram` for a GPU job. Unless you set `--name`,
GDAC derives a name like `script-53c908bfba27` from the request ID.
For a retry, keep the same request ID, options and script. A check never
submits the job or saves options for later.

Keep secrets out of the script. The JSON response to `submit` shows
`[redacted]` for the inline command. The job still stores the full script,
which people with permission to inspect the job can read.

### Change the resources for one run (Alpha 4)

Suppose the saved `train` template asks for two GPUs. To try a run on
two particular cards, use their registered names on the target node.

```sh
gdac check @train --node-id desk --gpu-cards top bottom
gdac submit @train --node-id desk --gpu-cards top bottom
```

To let GDAC choose any two cards and favor `desk`, use
`--gpu-count 2 --prefer-node-id desk` instead. The [resource flags](/gdac/reference/job-file/#resource-flags-alpha-4)
leave the saved template unchanged.

### Follow the first GPU placement (Beta 1)

Use the same flag for the check and the submission. Replace
`8d12f4c0` with an existing GPU job's ID.

```sh
gdac check comparison.toml --gpu-same-as 8d12f4c0
gdac submit comparison.toml --gpu-same-as 8d12f4c0
```

While the other job is queued, adding `--details` to the check can
show `gpu_start_pending` with exit code 2. You can still submit the
comparison. If the other job closes without starting, look for
`gpu_start_missing`. To wait for a
successful result too, add `--require 8d12f4c0:success`. Use
`--gpu-same-as self` to keep your own first placement across resumes.
See [Following a job](/gdac/reference/job-file/#following-a-job).

## Control a job

| Command | Effect |
| --- | --- |
| `gdac describe JOB TEXT` | Update the description. |
| `gdac rename JOB NAME` | Change the open name. The ID stays the same. |
| `gdac priority JOB VALUE` | Set an integer priority, `min` or `max`. Higher goes first. |
| `gdac can-preempt JOB false` | Prevent this job from interrupting others. |
| `gdac preemptible JOB false` | Protect this job from new interruptions. |
| `gdac pause JOB` | Request a pause. After a successful pause the job gives up its reservation. |
| `gdac resume JOB` | Return a paused job to the queue. |
| `gdac retry JOB` | Retry rejected preparations. |
| `gdac cancel JOB` | Request cancellation. |
| `gdac retry-cancel JOB` | Retry a failed cancellation while the original command is still running. |
| `gdac kill JOB` | Force a running job to stop. Unsaved work may be lost. |

A request can take time. Check `gdac job JOB` to see the result.
Both preemption flags also take `true`. A job needs interrupt and resume
commands to give way. See [Preemption and Recovery](/gdac/book/preemption-and-recovery/).

## Choose a node

Suppose your client connects through `desk` and you want to see jobs
assigned to a rented machine called `rent`.

```sh
gdac --via desk jobs --node rent
gdac --via desk node inspect rent
gdac --via desk package list --node rent
```

`--via desk` goes **before** the command and selects the API endpoint.
The arguments **after** the command depend on the task. Here `jobs`
filters by the latest attempt, `node inspect` takes a node ID, and
`package list` filters the catalog by replica location.

| Command | Purpose |
| --- | --- |
| `gdac nodes` | Check presence, readiness and capacity. A ready node can still be busy. |
| `gdac node inspect NODE` | Inspect devices, assignments and settings. |
| `gdac node sharing NODE on` | Allow jobs to share capacity. |
| `gdac node backfill NODE on` | Allow smaller jobs to pass a waiting job. |
| `gdac node auto-transfer NODE on` | Allow incoming automatic transfers. |
| `gdac node labels NODE LIST` | Replace node labels with a comma-separated list. |
| `gdac node gc NODE` | Preview cleanup of unused environment instances. |

The three switches accept `on` and `off`. If a node ID also names a
setting, separate it with `--`, as in `gdac node sharing -- labels on`.

## Manage membership

`gdac network list` answers “Who belongs to the network?” Use `gdac nodes`
to see who is online now.

| Command | Purpose |
| --- | --- |
| `gdac network list` | List members, invitations, roles and access. |
| `gdac network create` | Create a private network with the options supported by `init`. |
| `gdac network invite --id NODE` | Create an invitation. Keep the file private. |
| `gdac network join FILE` | Enroll using an invitation. |
| `gdac network access NODE LEVEL` | Set client access. Voting rights stay unchanged. |
| `gdac network leave` | Retire the local member. |
| `gdac network remove NODE` | Retire a member and leave its files in place. |
| `gdac network forget NODE` | Permanently abandon a lost member and fail its unresolved jobs. |
| `gdac network recover --out FILE` | Recover Admin access and save the replacement code. |
| `gdac network revoke NODE` | Update revocation lists on the signing host. |

**Forgetting a node is irreversible.** It requires Admin access, an expired
registration and a voting majority. Processes on the lost machine may
still be running. Jobs waiting for closure can become eligible. Read
`gdac help network forget` before proceeding. Use the standalone CLI
for recovery and revocation.

## Manage packages

`REF` stands for a version such as `datasets/project-a@1.3.0`. For local
file operations, use an absolute `PATH` on the target node. In Alpha 3,
[query the effective roots](#where-can-i-register-a-dataset) first. In Alpha 1
and Alpha 2, use the node's `inbox` or an approved link root. Workers can
store packages in all three versions. Entries gained storage in Alpha 2.

- `--via desk` chooses the API endpoint. For a voting target it must
  match that host. For package operations on a Worker or Entry, choose
  the voter handling the request. An Entry can relay catalog queries.
- `--node book` selects the storage host for a local file operation.
  For `package list` it filters the report.
- `--to book` selects a transfer destination. GDAC chooses the source.
  An Entry can send and receive manual copies and supply an automatic
  transfer. Only compute nodes and Workers run jobs and receive
  automatic copies.

| Command | Purpose |
| --- | --- |
| `gdac package list` | List replicas and transfers. |
| `gdac package inspect REF` | Inspect one version. |
| `gdac package link PATH REF` | Register an allowed directory in place. |
| `gdac package import PATH REF` | Copy a directory into managed storage. |
| `gdac package verify REF` | Check a replica against its manifest. |
| `gdac package unlink REF` | Unregister a link and leave the files in place. |
| `gdac package transfer REF --to NODE` | Request a copy on another node. |
| `gdac package pin REF` | Protect a replica from cleanup. |
| `gdac package unpin REF` | Allow ordinary cleanup again. |
| `gdac package allow-auto REF false` | Disable automatic transfer for **all versions** of that package. Use `true` to allow it. |
| `gdac package prune REF --node NODE` | Preview cleanup. |
| `gdac package rm REF --node NODE` | Delete one eligible managed replica. |
| `gdac package forget REF --node NODE --dry-run` | Preview forgetting a missing or damaged managed replica. |

An Operator or Admin publishing a new version with `link` or `import`
on a Worker or Entry must confirm the manifest or supply a trusted
[`--expected-digest`](/gdac/automation/scripts/#register-a-package-on-a-worker-or-entry).
Existing versions must match the catalog. Both roles support the same
replica commands. Environment cleanup with `node gc` is available on
voting hosts and Workers only.

A named `package forget` **applies immediately** without `--dry-run`.
The `--broken` sweep previews by default. Forgetting removes catalog
records and leaves damaged files on disk. Ordinary deletion requires
a verified, protected managed copy on another online voting host.
A Worker, an Entry or a writable link alone cannot meet that condition.

## Manage local templates

| Command | Purpose |
| --- | --- |
| `gdac template list` | List saved templates. |
| `gdac template new NAME` | Create a template in the editor. |
| `gdac template edit NAME` | Edit a template. |
| `gdac template show NAME` | Print its TOML. |
| `gdac template copy SOURCE NAME` | Copy a template. |
| `gdac template save JOB NAME` | Make a template from a job. Requires Operator or Admin access. |
| `gdac template rm NAME` | Delete a local template. |

## Reading results in scripts

See [Scripting the CLI](/gdac/automation/scripts/) for a complete example.
Put `--json` before a command that supports it. Check the exit code
and keep stdout and stderr separate. A failed command can write a
usable report to stdout and an error object to stderr.

| Command | Exit codes |
| --- | --- |
| `gdac --json check FILE --details` | `0` match, `1` no match, `2` invalid or inconclusive check. |
| `gdac --json package verify REF` | `0` verified, `1` failed. A mismatch can return the invalid replica on stdout. |

Read `error.code` on stderr for the cause. For `result_unknown`, inspect
state before retrying. For requests that support deduplication, keep
the same `--request-id` and payload. `gdac logs` streams the original
bytes and rejects `--json`.

## Updating older scripts

The CLI and TUI reject retired spellings. For example, a script that
used `gdac --node desk storage --node rent` should now use
`gdac --via desk package list --node rent`. Only the first `--node`
selected the endpoint. With `--json`, a retired command returns
`retired_syntax` on stderr and leaves stdout empty.

The table omits the leading `gdac`.

| Previous syntax | Current syntax |
| --- | --- |
| `network`, `invite`, `join`, `leave` | `network list`, `network invite`, `network join`, `network leave` |
| `remove`, `access`, `recover`, `revoke` | Use the same verb after `network`. |
| `node NODE`, `node NODE SETTING VALUE` | `node inspect NODE`, `node SETTING NODE VALUE` |
| `--node NODE gc` | `node gc NODE` |
| `storage` | `package list` |
| `link`, `import`, `verify`, `unlink`, `transfer`, `prune`, `allow-auto` | Use the same verb after `package`. |
| `pin REF true`, `pin REF false` | `package pin REF`, `package unpin REF` |
| `template`, `templates`, `template remove NAME` | `template list`, `template list`, `template rm NAME` |

## Added in Alpha 3

Check `gdac help node` and `gdac help job` on your machine. Before upgrading,
plan a [maintenance window](/gdac/installation/#upgrade-a-network).

### Where can I register a dataset?

If the dataset already lives on `book`, find out which directories
that machine allows before moving any files. Each approved directory
is a **package root**. It covers the directory itself and its descendants.

```sh
gdac --json --via desk node roots list --node book
```

Use an Operator or Admin client that can reach both the voting host
`desk` and the target `book`. Read `node` and the `path` and `source` of
each entry in `roots`. A successful empty list means no directory is
approved. An error leaves that question open.

| Command | Purpose |
| --- | --- |
| `gdac node roots list --node NODE` | Query the target's current package roots. |

To change access, work on the target host in a shell. Run
`gdac node roots add /data/project-a` to approve an existing directory.
You can then [register the dataset](#manage-packages). Adding the root
alone leaves the catalog unchanged.

`gdac node roots remove /data/project-a` takes effect immediately if no link
would lose access. Otherwise it lists the affected links and stops.
Use `--force` only to block new reads through those links while keeping
their records and files. Restoring a root requires another
`gdac package verify REF --node NODE` for each affected link.

### Reuse a job's outputs

| Command | Purpose |
| --- | --- |
| `gdac job export JOB NEW_DIR` | Copy outputs to the client. Add `--path SUBDIR` to select one directory. |
| `gdac package export REF NEW_DIR` | Copy a package to the client. Also accepts `--path SUBDIR` and `--node NODE`. |
| `gdac job publish JOB SUBDIR REF` | Register a directory under the successful job's `outputs/` in place. |
| `gdac job retry-publish JOB REF` | Retry a failed publication without rerunning the job. |
| `gdac job abandon-publish JOB REF` | Release a failed target's version reservation and keep its files. |

You can [collect files from a closed job](/gdac/automation/scripts/#when-can-a-script-collect-the-files)
once it has released its resources, even if the command failed. Use the
job ID after closure.

For example, `gdac job export JOB_ID ./metrics --path metrics` reads
`outputs/metrics` without scanning sibling checkpoints. For a package,
GDAC still checks the identity of the registered manifest. The destination
must be new.

On Alpha 1 and 2, use `gdac fetch JOB NEW_DIR` to copy all job outputs.
That command still works on Alpha 3 and later. It doesn't take `--path`.

To publish automatically, add `--publish demo/tokens@1.0.0=tokens`
to both `check` and `submit`. See [the producer and consumer](/gdac/book/from-preprocessing-to-training/).

### Check node storage

| Command | Purpose |
| --- | --- |
| `gdac node storage NODE` | Measure the node's usage and available space now. Requires Operator or Admin access. |
| `gdac node storage-limit NODE 200GiB` | Set a soft limit on additional package data. Use `unlimited` to remove the limit. |

Use `gdac --json node storage desk` to read a snapshot. For a Worker or
Entry, send the request through a voting host, for example
`gdac --json --via desk node storage book`. A failed query leaves usage
unknown. The report includes no file paths.

| JSON field | Meaning in bytes |
| --- | --- |
| `used_bytes`, `breakdown_bytes` | Logical file lengths and their breakdown. Hard links count once. |
| `limit_bytes` | Configured limit. `null` means unlimited. |
| `filesystem_available_bytes` | Available space on the package filesystem. |
| `available_bytes` | The smaller of that space and the unused budget, floored at zero. |
| `over_limit_bytes` | Usage above the limit, otherwise zero. |

The limit defaults to unlimited. Supply a positive whole byte count or
use binary units such as `GiB`. The node checks additional data when it
imports or receives files. It can refuse a transfer after the request was
accepted. Run `gdac --json package inspect NAME@VERSION` and check the
relevant transfer ID for `error_code` set to `storage_limit_exceeded`.
A manual and an automatic copy can have separate records.
Running jobs can continue writing. See
[what counts toward the limit](/gdac/book/packages-and-replicas/#how-much-room-is-left).

### Set preparation and cleanup limits

| Command | Purpose |
| --- | --- |
| `gdac node max-cpu-only-jobs NODE COUNT` | Compute and Worker nodes default to one CPU-only job. Zero disables CPU-only jobs. |
| `gdac node max-parallel-preparations NODE COUNT` | Limit concurrent preparations. The default is one. |
| `gdac node preparation-lookahead NODE COUNT` | Prepare one extra waiting job by default. Zero disables advance preparation. |
| `gdac node auto-gc NODE on` | Automatic environment cleanup defaults to on. Use `off` to disable it. |
| `gdac node instance-retention NODE 7d` | Retain used instances for seven days from the first confirmation that cleanup is safe. |

Use `gdac node gc NODE` to preview eligible instances. In Alpha 3,
`--pin INSTANCE_ID` protects one and `--unpin INSTANCE_ID`
removes that protection. Only `--apply` performs manual cleanup.

## Added in Beta 1

| Command | Purpose |
| --- | --- |
| `gdac runtime check NAME` | Refresh one runtime or use `--all` in place of the name. |
| `gdac runtime setup NAME` | Report that the built-in runtime is already configured. This changes nothing. |
| `gdac node allow-unsandboxed on` | Permit Unix execution locally for trusted jobs. Use `off` to withdraw permission. |

Run these commands on the Compute or Worker. Use `native`, `venv`
or `docker` for `NAME`. Put `--dir NODE_DIR` after the name, `--all`,
`on` or `off` to select another local node directory. These operations
are unavailable through `--via` and the dashboard.

The daemon checks all three runtimes at startup. While it's running,
`gdac runtime check --all` refreshes all three results. Checking one
leaves the others alone. The next node report carries the changes.
On a stopped node you get a preview using the current account.

For automation, use `gdac --json runtime check native` and inspect
`runtimes.native.status`. A completed check exits with code 0 even
when the runtime is `unavailable`. An `available` result includes
the backend. Built-in runtimes never need a separate setup step.

Only a local root administrator with the daemon stopped can change
`allow_unsandboxed`. It defaults to false. Native and venv prefer
Bubblewrap even when the option is on. Read [the runtime guide](/gdac/guides/runtime-setup/)
before enabling Unix execution. Jobs can access files their Unix
identity can reach and must respect GPU assignments.
