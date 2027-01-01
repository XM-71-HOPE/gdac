---
title: Job file reference
description: Look up the GDAC job and template fields, their defaults, valid combinations and CLI overrides.
prev: false
next: false
---

A job file is a TOML document. Give it a name, a host RAM budget and
a start command. For GPU work add a VRAM budget **per GPU**. A local
template uses the same format. Alpha 1 and Alpha 2 require a GPU request.
For newer features, [update the entire network](/gdac/installation/#upgrade-a-network).
Fields marked **Beta 1** are unavailable in the Alpha releases.

```toml
name = "where"

[requires]
ram = "1 GiB"

[requires.gpu]
vram = "1 GiB"

[commands]
start = 'echo "$GDAC_NODE_ID" > outputs/node.txt'
```

Save this as `where.toml`. On a running network, `gdac check where.toml`
checks the request against online nodes at idle capacity. It leaves
the queue, files and reservations unchanged. To run the job, use
`gdac submit where.toml`. Editing the file later leaves the submitted
job unchanged.

## Top-level fields

Put these **before the first table**. For example, `priority = 5` after
`[commands]` defines `commands.priority`, which GDAC rejects. Unknown
fields are errors.

| Field | Default | Meaning |
| --- | --- | --- |
| `name` | Required | Case-sensitive name, unique among open jobs. You can supply it with `--name`. |
| `description` | Empty | Notes visible to Viewers. Leave out secrets. |
| `priority` | `0` | Higher values go first. Ties keep the original queue order. |
| `can_preempt` | `true` | Allow this job to delay lower-priority jobs. |
| `preemptible` | `true` | Allow higher-priority jobs to interrupt this one if it has both `interrupt` and `resume`. |
| `auto_transfer` | `false` | Allow GDAC to copy missing packages when the source, destination and scheduling rules permit it. |
| `require` | `[]` | Events other jobs must have reached. |
| `when` | `[]` | States other jobs must be in at first launch. |
| `environment` | Native | Environment package reference or an inline definition. |

Names must be nonempty. GDAC rejects leading or trailing whitespace,
a leading `@` or `#`, colons, control characters and names that match
an existing job ID. A paused job keeps its name. A closed job frees
the name, so keep its ID to look it up later.

Descriptions accept up to 4,096 bytes of UTF-8. Newlines and tabs
are allowed. Other control characters and bidirectional controls are
rejected.

Use a signed 64-bit integer for `priority`. To select either end of the
range, write `"min"` or `"max"` instead of the corresponding number.
Set `can_preempt` and `preemptible` independently at the top level. A `[preemption]` table
is invalid. See [Priorities and Queues](/gdac/book/priorities-and-queues/)
and [Preemption and Recovery](/gdac/book/preemption-and-recovery/).

## Dependencies

Each entry in `require` or `when` is a string. All conditions must
hold for the first launch. GDAC resolves references to existing jobs
at submission and keeps their IDs even if the names change.

| Entry | Condition |
| --- | --- |
| `require = ["A"]` | Same as `["A:closed"]`. Success, failure and cancellation all count, even cancellation before launch. |
| `require = ["A:start"]` | A has started at least once. |
| `require = ["A:success"]` | A succeeded, including its `finalize` command if present. |
| `when = ["A:running"]` | GDAC can confirm A is running on a live node when authorizing the first launch. |

Use an open name, full ID or unique ID prefix. To resolve ambiguity,
write `"@A:success"` for a name or `"#8e66:success"` for an ID prefix.
A dependency orders work. Declare the files separately if the next
job needs the first job's results. See [Dependencies](/gdac/book/dependencies/).

## Host and GPU requirements

All the GPUs must be on **one node**. Use positive whole numbers
of bytes or strings with `B`, `KiB`, `MiB`, `GiB` or `TiB`. For example,
`"1536 MiB"` works where `"1.5 GiB"` and `"1536 MB"` fail.

| Table | Field | Meaning |
| --- | --- | --- |
| `[requires]` | `ram` | Required. Total host RAM for the job. |
| `[requires.node]` | `id` | Exact node ID. Omit to allow any node. |
| `[requires.node]` | `labels` | Array of labels the node must have. Defaults to `[]`. |

### Host memory in containers

On physical nodes, **Beta 1** caps host RAM at the smallest visible
hard limit in the daemon's memory cgroup and its parents. Available RAM
is bounded by the host reading and the remaining space under each
limit. Sibling usage and charged page cache can reduce that space.

This works with cgroup v2 and the v1 memory controller. `memory.high`
is a throttling threshold. Without a finite limit GDAC uses the host
readings. Hidden parents and tighter limits in a runtime can still
reduce the memory a program gets. Virtual nodes use their configured
budgets. Inspect the node with `gdac node inspect NODE`.

To see how much RAM a running job uses, run `gdac job JOB`. A reading
such as `>= 256 MiB (partial)` means GDAC could read only some of its
processes. If you use JSON, check `measured.ram_status`. A complete
sample includes `ram`, a partial sample includes `ram_lower_bound`, and
an unknown sample includes neither. Both values are in bytes. The
reservation in `requires.ram` still applies.

### CPU-only jobs (Alpha 3)

Omit `[requires.gpu]` entirely. An empty table, a count of zero, GPU
preferences, GPU exclusivity or an environment that requires a GPU
would invalidate this request. To reserve the whole host, set
`exclusive = "node"` under `[requires]`. For GPU jobs, specify the
exclusivity in one place. Conflicting settings are invalid.

A Compute or Worker with GPUs accepts one CPU-only job by default.
The [CPU-only limit](/gdac/reference/commands/#set-preparation-and-cleanup-limits)
counts jobs. Linux schedules individual threads. The same RAM, sharing,
queue and preemption rules apply. See the [preprocessing example](/gdac/book/from-preprocessing-to-training/).

### [requires.gpu]

| Field | Default | Meaning |
| --- | --- | --- |
| `vram` | Required | Memory on **each** selected card. |
| `count` | `1`, or the full set when following another job | Positive integer or `"all"` for every managed GPU on the node. Omit if using `cards`. |
| `cards` | Unset | Nonempty array of distinct, nonblank names assigned to cards on the node. Incompatible with `count`. |
| `vendor` | Any | Vendor required on each card. |
| `model` | Any | Model required on each card. |
| `labels` | `[]` | Array of labels required on every selected card. |
| `same_model` | `false` | Require a known, matching vendor and model across the set. |
| `same_as` (Beta 1) | Unset | Follow the first confirmed placement of another GPU job, or keep this job's first placement with `"self"`. |
| `exclusive` | `"none"` | `"gpu"` reserves the selected cards exclusively. `"node"` reserves the node exclusively. |

On a node using [Unix execution](/gdac/guides/runtime-setup/),
programs must honor `CUDA_VISIBLE_DEVICES`. GPU exclusivity governs
what GDAC schedules. It doesn't prevent a program from opening devices.

Names and labels match exactly. Vendor and model comparisons ignore
case, trim whitespace and collapse repeated whitespace. A request
for `"all"` applies the filters to the entire set. One mismatch
rules out that node. A job with `exclusive = "node"` still gets
only the cards it requested.

### Following a job

**Beta 1** accepts `same_as` in `[requires.gpu]`. Submit a GPU job
named `baseline` first. While it's open, you can submit this second
job to record the node where the comparison will run.

```toml
name = "comparison"
require = ["baseline:success"]

[requires]
ram = "2 GiB"

[requires.gpu]
same_as = "baseline"
vram = "10 GiB"

[commands]
start = 'echo "$GDAC_NODE_ID" > outputs/node.txt'
```

- The reference must resolve at submission. Use an open job's name,
  an ID or a unique ID prefix. Use `"@baseline"` to specify a name
  or `"#8d12f4c0"` to specify an ID prefix. For a closed job use the
  ID or prefix. `"self"` binds this job to its own first placement.
  `"@self"` selects
  a different open job named `self`. An unknown, ambiguous or CPU-only
  target is invalid. Renaming the referenced job preserves the binding.
- A plan or assignment cannot fix the placement. Until the referenced
  start command has run, the follower waits without preparing its
  environment, transferring inputs or reserving GPUs. If the target
  closes without starting, the follower stays blocked.
- The first confirmed start fixes the node and the **entire set of
  physical GPU UUIDs**, regardless of order or later resumes. Other
  requirements still apply, including any explicit count, card names,
  labels and memory budgets. An incompatible set leaves the job waiting.
- The target can still be running. The separate `require` line above
  makes the comparison wait for success. Each job has its own resource
  budget. `self` grants no queue priority or reservation during a pause.

### Preferences

`[prefers.node]` accepts `id` and `labels`. `[prefers.gpu]` accepts
`vendor`, `model` and `labels`. Each field scores one point for a
complete match. Omitted preferences add nothing. See the full
[placement order](/gdac/book/resources-and-placement/#placement-order)
for when these points matter.

## Input packages

Under `[requires.package]`, each key is an alias for an input directory. The
value supplies **both** `name` and `version`. For instance,
`dataset = { name = "datasets/project-a", version = "1.3.0" }` puts
that version under `inputs/dataset`.

- An alias has 1–96 ASCII letters, digits, dots, underscores or
  hyphens and must begin with a letter or digit. Quote an alias
  containing a dot to keep TOML from splitting the key. The alias
  `gdac-environment` is reserved.
- A package name consists of one or more such name components
  separated by `/`.
- Versions have three numeric parts with no leading zeros. Use
  `"1.3.0"` or `"==1.3.0"` for an exact match. Combine `==`, `>`,
  `>=`, `<` and `<=` with commas, as in `">=1.3.0, <2.0.0"`.
  Every comparison must hold. Wildcards such as `"1.x"` are invalid.

Each node prefers its highest available matching local version.
Once the job starts, later attempts use the same input manifests.
See [Package Versions and Replicas](/gdac/book/packages-and-replicas/).

### Prereleases and patterns (Alpha 3)

Specify a full three-part base version. An optional hyphen introduces
dot-separated identifiers of ASCII letters, digits and hyphens. Numeric
identifiers have no leading zeros. Build metadata (`+build`) is invalid.
For a given base the release sorts above every prerelease. Compare
identifiers left to right, numeric pairs as numbers, other pairs in ASCII
order, and numbers below text. A shorter identical prefix sorts first.

| Input constraint | What it selects |
| --- | --- |
| `1.3.0-alpha.2` | Exactly this prerelease. |
| `1.*.*` or `>=1.0.0, <2.0.0` | Releases with major version 1. |
| `1.*.0-alpha.*` | Exactly two prerelease fields, starting with `alpha`. The patch must be zero. |
| `>=1.1.0-alpha.2, <2.0.0` | Releases in range and matching prereleases of `1.1.0`. Skips `1.2.0-alpha.1`. |

Each `*` matches one whole field. Use a pattern on its own. Comparisons
take concrete versions. A comparison mentioning a prerelease admits
prereleases only for its own base, subject to every comparison in the
range. `1.x.0` is invalid. In `1.3.0-alpha.x` the `x` is literal.
Registration and publication always take an exact version.

## Publish outputs (Alpha 3)

Under `[publish]`, quote each key, for example
`"demo/tokens@1.0.0" = "tokens"`. The value selects a subdirectory
relative to `outputs/`. Omit the `outputs/` prefix. Absolute paths, dot
components, symlinks and duplicate targets are invalid. A job cannot
require the exact version it promises to produce.

Submission reserves all targets together. The producer must succeed
and release its resources. Check `publications` in `gdac --json job ID`
for the [separate outcome of each target](/gdac/book/from-preprocessing-to-training/#what-if-publication-fails).
A successful job alone doesn't guarantee the files are available.

## Environment

Choose one of the following forms. The `package` and `runtime`
fields belong in `[environment]`. Put runtime settings under
`[environment.config]`.

| Form | Settings |
| --- | --- |
| Native | Omit `environment` or set `runtime = "native"`. Takes no runtime settings. |
| Environment package | Set `package = "envs/train@1.0.0"`. Omit `runtime` and its settings. Alpha 1 and Alpha 2 require an exact version. Alpha 3 also accepts input constraints, for example `"envs/train@1.*.*"`. The top-level shorthand is `environment = "envs/train@1.0.0"`. |
| Python | Set `runtime = "venv"`. The only supported `manager` is `"uv"`, the default. Choose a project, list dependencies or omit both. |
| Docker (experimental) | Set `runtime = "docker"`. Supply only `image`, a nonempty image reference that doesn't begin with `-`. |

For `venv`, `project = "code"` selects the declared input alias
`code` for `uv sync --locked`. Alternatively, `dependencies = ["numpy==2.2.6"]`
installs those packages. Each entry must be nonblank and may not
start with `-`. Runtime preparation can download dependencies or
images even when `auto_transfer` is off.
See [Setting Up an Environment](/gdac/book/setting-up-an-environment/).

**Alpha 3** adds two independent venv settings. Set `python = "3.12"`
under `[environment.config]` for an inline venv, or under `[config]` in
the environment package's `gdac.toml`. Specify a Python 3 minor version.
GDAC uses `/usr/bin/python3.12` on the node. Omitting it selects
`/usr/bin/python3`. A missing interpreter can fail preparation after
a successful check.

Set `writable = false` under `[environment]` to permit read-only reuse
for a venv, including a packaged venv. The default is private and writable.
See [sharing a venv](/gdac/book/environments/#six-runs-of-the-same-program).

## Commands

Each field under `[commands]` is a shell script in a TOML string.
Use nonblank commands without NUL bytes. GDAC runs each with
`/bin/sh -c` in the job's working directory. Invoke Bash explicitly
for a script that needs it, for example `start = "bash inputs/code/run.sh"`.

| Field | When it runs |
| --- | --- |
| `start` | Required. First launch. |
| `interrupt` | Ask the running program to stop for a pause, preemption or cancellation. |
| `resume` | Start another attempt of the same job after an interruption. |
| `finalize` | After normal successful execution, before GDAC reports success. A nonzero exit fails the job. |
| `on_failure` | Handle a job failure. Failure of this hook never triggers another call. |

Supply `interrupt` and `resume` together or omit both. A successful
pause or preemption requires a successful interrupt and a clean exit
of the main command. GDAC sets no execution timeout on `interrupt`.
Wait for the trainer to confirm a recoverable checkpoint before
returning success on pause or preemption. See [Job Lifecycle](/gdac/book/job-lifecycle/#how-long-can-a-checkpoint-take)
to check which command is still running.

### Paths and variables

Every command starts in the job's working directory. The runtime supplies
absolute paths for the directories below. Alpha 4 uses `/job` as the root.
Use the relative names or the variables so your script can run with a
different root.

| Variable | Value inside the command |
| --- | --- |
| `GDAC_JOB_ID`, `GDAC_ATTEMPT_ID`, `GDAC_NODE_ID` | Identity of the job, attempt and executing node. |
| `GDAC_JOB_DIR` | The directory each command starts in (`.`). |
| `GDAC_INPUTS` | `inputs/`, one directory per alias. Treat these as read-only. [Unix permissions](/gdac/guides/runtime-setup/) govern linked files on the Unix backend. |
| `GDAC_OUTPUTS` | `outputs/`, writable across attempts of the same job. |
| `GDAC_TMP`, `TMPDIR` | `tmp/`, fresh for each attempt. |
| `GDAC_PROGRESS` | File for an optional UTF-8 status message of up to 256 bytes. |
| `GDAC_INTERRUPT_REASON` | During `interrupt`, one of `pause`, `preempt` or `cancel`. |
| `CUDA_VISIBLE_DEVICES` | Comma-separated IDs of the selected devices. |

For example, the [dataset exercise](/gdac/book/working-with-packages/#try-changing-the-original)
reads `inputs/dataset/validation.txt`. If the script changes into the dataset
directory first, the relative path `outputs/` would point inside the
read-only package. Use the absolute output path instead.

```sh
cd "$GDAC_INPUTS/dataset" && cat validation.txt > "$GDAC_OUTPUTS/validation.txt"
```

Each hook starts back in the job's working directory. Use `outputs/` for
checkpoints. A top-level `output` field is invalid.
Once the job has closed and released its resources, use
[`gdac job export JOB NEW_DIR`](/gdac/reference/commands/#reuse-a-jobs-outputs)
to copy its outputs to your machine. On Alpha 1 or 2, use `gdac fetch JOB NEW_DIR`.

## Example with a locked Python project

This file assumes a registered project containing `uv.lock` and the
two scripts below. The trainer accepts a dataset path and writes
checkpoints under `outputs/`. The interrupt script waits for a safe stop.

```toml
name = "train"
description = "Measure throughput on two cards of the same model."
priority = 5
can_preempt = false
auto_transfer = true

[requires]
ram = "32 GiB"

[requires.gpu]
count = 2
vram = "12 GiB"
same_model = true
exclusive = "gpu"

[prefers.gpu]
labels = ["quiet"]

[requires.package]
code = { name = "projects/train", version = "0.7.1" }
dataset = { name = "datasets/project-a", version = ">=1.3.0, <2.0.0" }

[environment]
runtime = "venv"

[environment.config]
project = "code"

[commands]
start = "python inputs/code/train.py --data inputs/dataset"
interrupt = "python inputs/code/checkpoint.py"
resume = "python inputs/code/train.py --data inputs/dataset --resume"
```

## CLI overrides

These options work with both `gdac check` and `gdac submit`, for
files and local templates. They affect just that invocation.

| Option | Effect |
| --- | --- |
| `--name NAME` | Supply or replace `name`. |
| `--description TEXT` | Replace the description. Use `--description ""` to clear it. |
| `--require JOB[:EVENT]`, `--when JOB:running` | Append conditions to the corresponding arrays. Repeat to add more. |
| `--publish NAME@VERSION=SUBDIR` | Append a publication target (Alpha 3). Repeat for distinct targets. |
| `--auto-transfer` | Enable automatic package transfers. A check only looks up possible sources. |
| `--exclusive`, `--exclusive-node` | Override `exclusive` with `"gpu"` or `"node"`. Choose at most one. |

For example, `gdac check @train --name train-2 --exclusive-node`
checks the `train` template as `train-2` with a request for exclusive
use of a node. The check makes no reservation.
See the [command reference](/gdac/reference/commands/) for related actions.

### Resource flags (Alpha 4)

Use these flags with a file, a template or a
[single shell script](/gdac/reference/commands/#submit-a-script-alpha-4).
The middle column sets requirements. A preference only affects the
[order of eligible placements](/gdac/book/resources-and-placement/#placement-order).

| Field | Required (`requires`) | Preferred (`prefers`) |
| --- | --- | --- |
| `ram` | `--ram 32GiB` | — |
| `node.id` | `--node-id desk` | `--prefer-node-id desk` |
| `node.labels` | `--node-labels lab fast` | `--prefer-node-labels lab fast` |
| `gpu.vram` | `--vram 12GiB` per card | — |
| `gpu.count` | `--gpu-count 2` or `--gpu-count all` | — |
| `gpu.cards` | `--gpu-cards top bottom` | — |
| `gpu.vendor` | `--gpu-vendor NVIDIA` | `--prefer-gpu-vendor NVIDIA` |
| `gpu.model` | `--gpu-model Y16` | `--prefer-gpu-model Y16` |
| `gpu.labels` | `--gpu-labels quiet` | `--prefer-gpu-labels quiet` |
| `gpu.same_model` | `--gpu-same-model` | — |
| `gpu.same_as` (Beta 1) | `--gpu-same-as self` or `--gpu-same-as JOB` | — |

Put the file or `@template` before the first list of cards or labels.
Separate values with spaces. Quote a name containing spaces. A comma
is part of the name. Repeating a list flag collects the values for
this invocation and replaces the corresponding list in the file.

`--gpu-cards` replaces a saved count. Conversely, `--gpu-count` removes
the restriction to the saved card names. Supplying both flags in one
command is an error. The per-card memory budget, model and other
settings stay in effect unless you change them too. For example,
`--gpu-same-model=false` lets you drop a template's same-model rule
for one run. GPU preferences require a GPU request.
