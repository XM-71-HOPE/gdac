---
title: Job file reference
description: Look up the GDAC job and template fields, their defaults, valid combinations and CLI overrides.
prev: false
next: false
---

A job file is a TOML document. You need a name, a host RAM budget,
a VRAM budget **per GPU** and a start command. A local template uses
the same format.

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
| `environment` | Native | Exact environment package reference or an inline definition. |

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

### [requires.gpu]

| Field | Default | Meaning |
| --- | --- | --- |
| `vram` | Required | Memory on **each** selected card. |
| `count` | `1` | Positive integer or `"all"` for every managed GPU on the node. Omit if using `cards`. |
| `cards` | Unset | Nonempty array of distinct, nonblank names assigned to cards on the node. Incompatible with `count`. |
| `vendor` | Any | Vendor required on each card. |
| `model` | Any | Model required on each card. |
| `labels` | `[]` | Array of labels required on every selected card. |
| `same_model` | `false` | Require a known, matching vendor and model across the set. |
| `exclusive` | `"none"` | `"gpu"` reserves the selected cards exclusively. `"node"` reserves the node exclusively. |

Names and labels match exactly. Vendor and model comparisons ignore
case, trim whitespace and collapse repeated whitespace. A request
for `"all"` applies the filters to the entire set. One mismatch
rules out that node. A job with `exclusive = "node"` still gets
only the cards it requested.

### Preferences

`[prefers.node]` accepts `id` and `labels`. `[prefers.gpu]` accepts
`vendor`, `model` and `labels`. Each field scores one point for a
complete match. Omitted preferences add nothing. See the full
[placement order](/gdac/book/resources-and-placement/#placement-order)
for when these points matter.

## Input packages

Under `[requires.package]`, each key is an alias for an input directory. The
value supplies **both** `name` and `version`. For instance,
`books = { name = "datasets/books", version = "1.3.0" }` puts
that version under `inputs/books`.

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
See [Packages and Replicas](/gdac/book/packages-and-replicas/).

## Environment

Choose one of the following forms. The `package` and `runtime`
fields belong in `[environment]`. Put runtime settings under
`[environment.config]`.

| Form | Settings |
| --- | --- |
| Native | Omit `environment` or set `runtime = "native"`. Takes no runtime settings. |
| Environment package | Set `package = "envs/train@1.0.0"`. Use an exact version and omit `runtime` and its settings. The top-level shorthand is `environment = "envs/train@1.0.0"`. |
| Python | Set `runtime = "venv"`. The only supported `manager` is `"uv"`, the default. Choose a project, list dependencies or omit both. |
| Docker (experimental) | Set `runtime = "docker"`. Supply only `image`, a nonempty image reference that doesn't begin with `-`. |

For `venv`, `project = "code"` selects the declared input alias
`code` for `uv sync --locked`. Alternatively, `dependencies = ["numpy==2.2.6"]`
installs those packages. Each entry must be nonblank and may not
start with `-`. Runtime preparation can download dependencies or
images even when `auto_transfer` is off. See [Environments](/gdac/book/environments/).

## Commands

Each field under `[commands]` is a shell script in a TOML string.
Use nonblank commands without NUL bytes. GDAC runs each with
`/bin/sh -c` in `/job`. Invoke Bash explicitly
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
of the main command. See [Job Lifecycle](/gdac/book/job-lifecycle/)
for cancellation and failure handling.

### Paths and variables

| Variable | Value inside the command |
| --- | --- |
| `GDAC_JOB_ID`, `GDAC_ATTEMPT_ID`, `GDAC_NODE_ID` | Identity of the job, attempt and executing node. |
| `GDAC_JOB_DIR` | `/job`, the working directory. |
| `GDAC_INPUTS` | `/job/inputs`, containing read-only package directories. |
| `GDAC_OUTPUTS` | `/job/outputs`, writable across attempts of the same job. |
| `GDAC_TMP`, `TMPDIR` | `/job/tmp`, fresh for each attempt. |
| `GDAC_PROGRESS` | File for an optional UTF-8 status message of up to 256 bytes. |
| `GDAC_INTERRUPT_REASON` | During `interrupt`, one of `pause`, `preempt` or `cancel`. |
| `CUDA_VISIBLE_DEVICES` | Comma-separated IDs of the selected devices. |

Use `outputs/` for checkpoints. A top-level `output` field is invalid.
Use `gdac fetch JOB NEW_DIR` to copy outputs out after closure and release.

## Example with a locked Python project

This file assumes a registered project containing `uv.lock` and the
two scripts below. The trainer accepts a dataset path and writes
checkpoints under `outputs/`. The interrupt script waits for a safe stop.

```toml
name = "books"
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
books = { name = "datasets/books", version = ">=1.3.0, <2.0.0" }

[environment]
runtime = "venv"

[environment.config]
project = "code"

[commands]
start = "python inputs/code/train.py --data inputs/books"
interrupt = "python inputs/code/checkpoint.py"
resume = "python inputs/code/train.py --data inputs/books --resume"
```

## CLI overrides

These options work with both `gdac check` and `gdac submit`, for
files and local templates. They affect just that invocation.

| Option | Effect |
| --- | --- |
| `--name NAME` | Supply or replace `name`. |
| `--description TEXT` | Replace the description. Use `--description ""` to clear it. |
| `--require JOB[:EVENT]`, `--when JOB:running` | Append conditions to the corresponding arrays. Repeat to add more. |
| `--auto-transfer` | Enable automatic package transfers. A check only looks up possible sources. |
| `--exclusive`, `--exclusive-node` | Override `exclusive` with `"gpu"` or `"node"`. Choose at most one. |

For example, `gdac check @books --name books-2 --exclusive-node`
checks the `books` template as `books-2` with a request for exclusive
use of a node. The check makes no reservation.
See the [command reference](/gdac/reference/commands/) for related actions.
