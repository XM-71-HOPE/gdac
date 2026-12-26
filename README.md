# GDAC Dispatches All Compute

GDAC schedules GPU jobs across Linux nodes. It can interrupt cooperative
training jobs, run higher-priority work and restore the original jobs in
order. A compute majority elects a scheduler. Executors keep local evidence
so that a new scheduler can reconcile work after a crash.

Start with [one virtual device](#run-a-private-development-node), the
[terminal dashboard](#interactive-dashboard) or a [multi-node setup](#deploy-multiple-nodes).
See [validation and limits](DEVELOPMENT.md), [design](DESIGN.md) and
[contributing](CONTRIBUTING.md).

This first version targets a small fleet under one trusted operator.
Use disposable inputs for initial trials. Test the real checkpoint and
resume commands for each workload before relying on automated preemption.

## Simulate a scheduling round

Build with Go 1.26 or newer, then run either example without a GPU. The simulation reads a
snapshot, prints a proposed plan and exits. It runs no commands, transfers no
files, and reserves no devices.

```sh
go build -o bin/gdac ./cmd/gdac
bin/gdac plan examples/recovery.json
bin/gdac plan --json examples/nested.json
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

## Run a private development node

Use Linux with `openat2`, unprivileged user namespaces, Bubblewrap (`bwrap`)
and `/bin/sh`. Pick a **new** directory for the deployment. The virtual device
is a scheduling budget for testing. Commands still run on the host CPU.

```sh
go build -o bin/ ./cmd/...
bin/gdac init --dir "$HOME/gdac-demo" --virtual 16GiB
bin/gdacd --dir "$HOME/gdac-demo/nodes/local"
```

In another terminal, from the repository root:

```sh
export GDAC_HOME="$HOME/gdac-demo/client"
bin/gdac status
bin/gdac check examples/job.toml
bin/gdac --request-id first-demo submit examples/job.toml
bin/gdac status job-1
bin/gdac logs job-1
```

While the example is running, try `bin/gdac pause job-1`, then wait for
`paused` and run `bin/gdac resume job-1`. The resumed attempt can read the
original output. Use `bin/gdac --json status job-1` for individual commands
and their outcomes. The output directory for this example is
`$HOME/gdac-demo/nodes/local/work/outputs/job-1`.

Stop the daemon with Ctrl+C. Restart it manually using the same directory.
Quitting the daemon does not cancel jobs. Use `cancel JOB` to request the
configured cooperative stop, or `kill JOB` to explicitly force a stop.
A suspended job may need to resume before cancellation.

The default loopback deployment uses ports 9870–9872. The new directory
contains administrator credentials in `client/`, private node credentials
under `nodes/` and signing keys under `offline/`. Keep these directories out
of source control and job inputs. Anyone with the client key can run commands.
For physical NVIDIA GPUs, omit `--virtual` at initialization and check
`nvidia-smi` on the host. The default physical node disallows sharing.
To allow sharing, set `hardware.concurrent` to true in its configuration
before startup. Set `hardware.backfill` separately to let smaller jobs
bypass a busy queue head. Use `gdac --json status` to see physical UUIDs
and detected model names. To manage only particular devices, set
`hardware.gpus` to an array of objects containing `uuid`, `name` and
optional `labels`. Physical capacity and model still come from the driver.
An explicit subset must be present in full.

## Work with packages

Node paths are local to the server selected by `--node`. By default, create
an `inbox` directory under that node's directory and put a dataset in it.
Additional allowed paths can be set as absolute `link_roots` on that node.
Never authorize a directory containing node credentials. The package scanner
rejects symbolic links. A link leaves the external directory in place. An
import copies its contents into managed storage.

```sh
bin/gdac link "$HOME/gdac-demo/nodes/local/inbox/books" datasets/books@1.4.0
bin/gdac verify datasets/books@1.4.0
bin/gdac storage
```

Add a package requirement to a job and refer to `inputs/books` in its commands.

```toml
[requires.package]
books = { name = "datasets/books", version = ">=1.2.0, <2.0.0" }
```

Use `gdac transfer datasets/books@1.4.0 --to NODE` for an explicit transfer.
The command returns a transfer ID. Check `gdac storage` for completion.
`gdac submit job.toml --auto-transfer` allows the scheduler to fill a missing
input on an otherwise idle node. Use `gdac allow-auto datasets/books@1.4.0 false`
to disable automatic transfer of all versions of the package. Preview cleanup
with `gdac prune --node NODE --auto --unused-for 7d`. Applying the preview
requires repeating the selection with `--apply`. A writable external link
alone cannot justify removing the last managed copy.

## Interactive dashboard

With `GDAC_HOME` set to your client directory, run `bin/gdac tui`. The
dashboard refreshes once per second. A connectivity error marks the last
snapshot as disconnected. The dashboard never schedules work locally.

| Key | Action |
| --- | --- |
| Tab | Switch between jobs and nodes |
| ↑ / ↓ or k / j | Move the selection |
| / | Filter job names and IDs. Submit an empty filter to clear it |
| s | Submit a TOML job from a local path |
| p / r | Pause or resume the selected job |
| + | Enter a new priority, including min or max |
| c | Request cancellation after typing yes |
| Esc | Dismiss a prompt |
| q / Ctrl+C | Quit without stopping the daemon |

Use a terminal of at least 51 columns and 12 rows. Set `NO_COLOR=1` to
disable colors. Force termination remains an explicit CLI command.

## Deploy multiple nodes

Start with an offline machine and a new directory. Replace the example IPs
with addresses assigned to the hosts on your private network. All three
compute hosts need to reach one another on TCP ports 9870 (GDAC), 9871
(control client) and 9872 (voter replication). Operator clients only use
9870. Keep clocks synchronized. Every control-plane host, including any
entry-only host, must be trusted with cluster state and job execution.
This release targets one administrative domain.

```json
[
  {"id":"a", "host":"10.0.0.11", "port":9870},
  {"id":"b", "host":"10.0.0.12", "port":9870},
  {"id":"c", "host":"10.0.0.13", "port":9870}
]
```

Save the list in `machines.json`, then run
`bin/gdac init --dir ./deployment --topology machines.json`. Distribute
only the matching `nodes/ID` directory to each machine. Start
`gdacd --dir /path/to/ID` on each machine. Keep `offline/` and its signing
keys offline. Give the operator the `client/` directory. Use
`gdac --dir /path/to/client status` to confirm all three nodes are visible.
Add `"entry_only":true` at initialization to run an additional API endpoint
outside the voter set. Membership is static. Two voters require both to
dispatch. Three require two.

By default, status, checks and job actions try the next endpoint after
connection failure. Job actions reuse their original request ID. Use
`--node ID` to pin a specific endpoint. Package operations address a specific
host and do not change destinations on error.

To revoke a node, run `gdac revoke --dir ./deployment NODE` on the offline
deployment. Distribute the updated `control/revoked.der` and
`api/revoked.der` to the corresponding directories of remaining nodes,
and `client/revoked.der` to clients. Restart the remaining daemons manually
to close existing connections. Verify quorum before removing any voter.
Revocation cannot recover data already copied or revoke a command grant
already delivered. Certificates issued at initialization last one year.

## Environment and retention

Each job runs its command string via `/bin/sh -c` in `/job`. Invoke
`bash train.sh` if a file needs Bash. Paths under `inputs/ALIAS` are
read-only. The writable `outputs/` survives suspension, cancellation and
environment cleanup. Use `tmp/` for per-attempt coordination. GDAC sets
`GDAC_JOB_ID`, `GDAC_NODE_ID`, `GDAC_ATTEMPT_ID`, `GDAC_JOB_DIR`,
`GDAC_INPUTS`, `GDAC_TMP`, `GDAC_OUTPUTS` and `CUDA_VISIBLE_DEVICES`.
Interrupt commands also get `GDAC_INTERRUPT_REASON`.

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

Preparation may download dependencies on multiple eligible nodes without
reserving a device. Only one assignment can run. Once a command has
started, subsequent attempts use the original private instance and exact
input manifests. Changes inside its venv persist for that job. A missing
instance at resume is an execution failure. Correct the cause and submit
a new job. Inspect disposable private environments with `gdac --node ID gc`
and repeat with `--apply` to remove eligible instances. This leaves outputs,
shared caches and package directories in place.

The Docker adapter is experimental. Set `runtime = "docker"` and specify
`image` in `[environment.config]`. It needs a working Docker CLI and
engine, GPU support for physical cards, and an image with a shell, sleep
and ln. Build a static helper with `CGO_ENABLED=0 go build -o bin/gdacd ./cmd/gdacd`
when using a different container userspace. A preserved container requires
unchanged device and input bindings on resume.

## Reuse a job and follow its progress

Keep a TOML file in `$GDAC_HOME/templates/train.toml`. Use `gdac templates`
to list local definitions. Run `gdac check @train`, then
`gdac submit @train` or enter `@train` at the dashboard submission prompt.
Each submission snapshots a new job. Supply a stable `--request-id` before
the command when retrying an uncertain request.

```sh
bin/gdac priority job-1 10
bin/gdac preemptible job-1 false
bin/gdac can-preempt job-1 false
bin/gdac submit evaluate.toml --require job-1:success
bin/gdac fetch job-1 ./results-1
```

Priority can be `min`, an integer, or `max`. Ties keep their original
enqueue order. A higher priority can interrupt only jobs with a lower
priority, both stop and resume commands, and permission to yield. The
incoming job also needs permission to preempt. GDAC prefers a free fit.
`--exclusive` requests the selected GPUs exclusively. Use `--exclusive-node`
for the entire machine. See [GPU requests](SCHEDULER.md) for model, label,
count and named-card matching.

Multiple `--require` conditions must all hold. An omitted event means
`closed`, including failure and cancellation. Use `start` after actual
launch, `success` for successful completion including foreground finalize,
or `--when job-1:running` for a live check at first launch only. A dependency
does not copy outputs to another node.

Write a short UTF-8 message (up to 256 bytes) to `$GDAC_PROGRESS` from a
running job. The terminal displays it as an observation. Even a message
of 100% does not close the job. Use `fetch` after closure and release.
GDAC verifies the output tree before publishing it under a new local name.
The parent directory must exist. Symlinks and special files are rejected.

## Failure handling

- A job blocked on failed preparations lists the affected nodes. Repair the
  cause, then use `gdac retry JOB`. Unconfirmed launches retain their claim.
- An interrupt script must wait for a recoverable state before returning
  success. GDAC also waits for the original execution unit to exit. Use
  `gdac retry-cancel JOB` only after an explicit cancellation failure with
  the main command confirmed running.
- `on_failure` runs at most once for the reported failure. Its own failure
  is recorded separately. A failed foreground `finalize` fails the job.
  For independent retries, make uploading a separate job depending on
  training success.
- Preserve the node's private state and manually restart a crashed daemon.
  Do not launch another copy of a job whose execution is unknown. If a
  watcher and its evidence are both lost, this release conservatively
  retains the reservation. Inspect the original machine before intervening.
