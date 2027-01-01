---
title: Scripting the CLI
description: Separate reports from diagnostics, check a job's fit, retry an uncertain submission and collect the right outputs.
prev: false
next: false
---

A script submits a job. The terminal loses its connection before
the receipt arrives. If the script starts over, how many training
runs will you have paid for?

There are two IDs worth writing down. You choose a **request ID**
before sending a change. GDAC assigns a **job ID** when it accepts
a submission. The first lets you repeat a request safely. The second
lets you follow the job for the rest of its life.

## Read three results

Put `--json` before the command. Capture the exit status, stdout
and stderr separately. Try this in Bash with a job file named
`train.toml` and a running network. Keep this shell open.

```sh
reports=$(mktemp -d)
echo "Reports in ${reports:?}"
rc=0
gdac --json check train.toml --details \
  > "$reports/check.json" 2> "$reports/check.err" || rc=$?
printf 'Exit %s\n' "$rc"
cat "$reports/check.json"
cat "$reports/check.err" >&2
```

A negative check can write to **both** files. Merging the streams
can leave you with two JSON documents where your parser expects
one. Read `error.code` from a structured diagnostic and keep
`error.message` for the person investigating it. Allow for an
empty stream, a client that didn't start or an interrupted response.

| `check` exit | Meaning | What to do |
| --- | --- | --- |
| 0 | At least one confirmed online node fits at idle capacity. | Inspect which inputs it would use. |
| 1 | No node matches, including when there are no confirmed execution nodes. | Read the per-node results before deciding what to change. |
| 2 | Invalid input, a failed request or an inconclusive check with no match. | Read the diagnostic. A full report may be absent. |

These codes belong to `check`. For example, `package verify` returns
1 on failure and can still describe a mismatched replica on stdout.
`logs` streams bytes and rejects `--json`.

### Reading the detailed report

In the [two-node exercise](/gdac/guides/add-a-worker/) the 12 GiB
job fits on `lab` alone. Here are the fields that explain exit 0.

| Field | Value |
| --- | --- |
| `nodes.desk.result` | `blocked` |
| `nodes.desk.code` | `vram` |
| `nodes.lab.result` | `ready` |

Change the request to 20 GiB. Both nodes are now `blocked` and the
command exits 1. A malformed TOML file exits 2 before a node can
be checked.

`--details` matters. Without it, the JSON report is a map from node
IDs to messages. With it, branch on `nodes[ID].result` and `code`.
An `unknown` result doesn't prevent exit 0 if a different node fits.

| Result | Node codes |
| --- | --- |
| `ready` | `local` |
| `transferable` | `transfer` |
| `blocked` | `node_id`, `node_label`, `ram`, `vram`, `no_gpu`, `gpu_match`, `gpu_set`, `hardware`, `missing_inputs`, `cpu_disabled` (Alpha 3) |
| `blocked` (Beta 1) | `gpu_start_missing`, `gpu_reference`, `gpu_node`, `gpu_missing`, `runtime_unavailable` |
| `unknown` | `resource_unavailable`, `gpu_unverified`, `gpu_start_pending` (Beta 1) |

When [following another job](/gdac/reference/job-file/#following-a-job),
`gpu_start_pending` means you can submit now and wait for its first
start. Exit 2 in this case does not mean the job file is invalid.
`gpu_start_missing` means there is no usable first placement, for
example because the target was cancelled before it started. Retrying
that check won't give it one. Check the saved ID for `gpu_reference`.
`gpu_node` points to the wrong node and `gpu_missing` to a missing
physical GPU on the right node.

For `runtime_unavailable`, read the reason and inspect the node.
If you've repaired the runtime, [refresh the report](/gdac/guides/runtime-setup/)
on the execution node. The two checks answer different questions.
`gdac check` evaluates the job against the last report.
`gdac --json runtime check native` updates Native's result on a
running node and exits 0 even when `runtimes.native.status` is
`unavailable`.

The code `cpu_disabled` means the node accepts no CPU-only jobs.
A `missing_inputs` result can include a matching
reservation in `nodes[ID].inputs[ALIAS].expected_from`, keyed by the full `NAME@VERSION`.
That job may still be producing the data. Check
[each publication](/gdac/book/from-preprocessing-to-training/#what-if-publication-fails)
before treating its results as available.

After hardware matches, read `nodes[ID].inputs[ALIAS]` for each
declared package. The environment alias is `gdac-environment`.
A resolved input has a version and source. Possible codes are
`local`, `transfer`, `missing_local`, `destination_disabled`,
`package_disabled` and `no_source`. One transferable input doesn't
help if the node is still missing another.

Use `--auto-transfer` on the check to include potential sources.
Authorizing copies for the actual job requires the setting on the
submission or in the TOML. Neither form of check reserves capacity.

## One request, one job

Suppose you have reviewed the commands and are ready to **submit**
`train.toml`. Choose a unique request ID for this operation on this
network. Save it and a private copy of the submitted file before
sending anything. This Bash example uses a Linux UUID and the
directory from the previous example.

```sh
(
  set -eu
  mkdir "${reports:?}/submission"
  cp train.toml "$reports/submission/train.toml"
  cd "$reports/submission"
  cat /proc/sys/kernel/random/uuid > request-id
  request=$(cat request-id)
  gdac --json --request-id "$request" submit train.toml \
    > receipt.json 2> submit.err
)
```

On success, read `id` from `receipt.json` inside `$reports/submission`
and save it with the experiment. The receipt records acceptance.
Training can still be queued.

If the reply is missing or `error.code` is `result_unknown`,
inspect `gdac --json jobs -a` first. Keep the original files. If
you still need to retry, use the **same client, request ID, job
definition and options**. Run this only to repeat that one request.

```sh
(
  set -eu
  cd "${reports:?}/submission"
  request=$(cat request-id)
  gdac --json --request-id "$request" submit train.toml
)
```

If the original submission succeeded, the repeated request gives
you the same job ID, even after closure. A different payload with
the same request ID is a conflict. A different request ID can create
another job. A template edited between calls can change the payload.

Explicit request IDs apply to submission, job edits and controls,
node policy changes and, in Alpha 3, `job publish`,
`job retry-publish` and `job abandon-publish`. Package operations, membership changes
and read-only commands reject them. For those operations, inspect
the relevant state before deciding what to do about a lost reply.

## Register a package on a Worker or Entry

A script importing a new version from a remote Worker needs the
expected **manifest digest**. The same rule applies to an Entry
starting with `v0.1.0-alpha.2`. Get all 64 lowercase hex
digits from an independent trusted source. Here `desk` is a voter,
`book` is the Entry and the directory is on `book`.

```sh
gdac --json --via desk package import /approved/dataset datasets/project-a@1.4.0 \
  --node book --expected-digest "${DIGEST:?}"
```

For a new version, omitting the digest with `--json` leaves stdout
empty and returns a nonzero exit. Look for
`publication_confirmation_required` in `error.code` on stderr.
The preview in `error.details` includes `node`, `ref`, `size` in bytes
and `digest`. Passing that digest straight back would let the remote
host approve its own files. The same checks apply to `package link`.
For an existing version, GDAC already has the digest in its catalog.

A host reporting a failed file operation can return
`entry_storage_failed` or `worker_storage_failed`. If the result is
`result_unknown`, inspect the catalog and reconcile the operation
before retrying.

## When can a script collect the files?

Read `gdac --json job JOB_ID` with the full ID. A loop should have a
poll interval, a deadline and a way to report uncertainty.

1. Read `state` for the latest observation. Use `attempts` for
   history. At `unknown`, restore contact and reconcile before
   deciding what ran.
2. A terminal state is `succeeded`, `failed` or `cancelled`.
   Require `succeeded` if a later step needs a successful result.
3. Check `started: true`. A job cancelled before starting has no output
   directory. On the last attempt, look for `released: true` and no
   `uncertain` reason. Wait until the job's `allocation` field disappears.
   The node can report release one update before the scheduler removes
   the allocation. If the reports disagree, poll the same job ID again.
4. With Operator or Admin access, run `gdac --json job export JOB_ID NEW_DIR`.
   On Alpha 1 or 2, use `gdac --json fetch JOB_ID NEW_DIR`. Both return
   `job_id` and `directory`. Choose a fresh destination and keep the
   execution node reachable.

Keep the report directory private. It can contain commands, paths
and machine details. Retain the request and job IDs for as long as
you may need to reconcile the run.
