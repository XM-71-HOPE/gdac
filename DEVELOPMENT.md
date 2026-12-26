# GDAC development status

The [acceptance plan](DESIGN_REVIEW.md#验收计划) defines the release criteria.
An entry here describes what has actually been exercised. Design documents
describe the target.

| Area | Status |
| --- | --- |
| Scheduling and resource graph | Weighted peak tested against all legal return orders on 254,253 small cases. Release preserves waits in T34 and T36. Offline planner and CLI tested on recovery, multidimensional commitments, priority and GPU matching (T18, T24, T29, T31–36, T38–49, T55–56, T63 scheduling cases). No runtime or cluster in these tests. |
| Job lifecycle, dependencies and command grants | TOML spec validation, request deduplication, deterministic transitions and leader reconciliation tested with synthetic executor evidence. Includes T01, T03, T04, T15, T20–21, T50–54, T58, T60, T64, T66–67 paths. CLI integration covers check, deduplicated submit, pause, resume, finalize, logs and node recovery. |
| Replicated state, authenticated node communication and failover | A three-member embedded etcd test with TLS and an entry-only client checks election, stale term and stale snapshot rejection, persistence of a simulated grant and minority loss of quorum. Separate three-daemon integration test T65 kills the leader, waits for takeover, lets a real shell exit and restarts the original daemon. One launch and authorized finalize verified on loopback with virtual GPU budgets. |
| Execution and supervision | Real Bubblewrap commands, duplicate delivery, explicit termination, adopted descendants, read-only inputs and uv instance reuse across attempts passed on Linux. Docker adapter unverified against a live engine. |
| Package transfer, cleanup and isolated environments | T07 staging, T22 and T30 automatic transfers, T61 repair and T68 retention checks tested. Two-daemon TLS transfer, job input read, deduplication and protected cleanup exercised with a small local package. |
| Terminal client and operations guide | English CLI and TUI, interactive selection, submission and controls. A separate pseudo-terminal smoke test reached a live daemon, switched views and verified terminal restoration on exit. |

## Replicated state

Each compute daemon hosts one embedded etcd voter. The scheduler competes for
a leased key with a compare-and-swap transaction. A commit checks the key's
creation revision, the lease, presence revisions, and the durable record's
modification revision. Entry-only nodes cannot campaign. A failed RPC leaves
the outcome uncertain. Always reread and identify operations by ID.

Use `go test -v ./internal/cluster` for the loopback cluster test. It creates
temporary certificates and storage, with no permanent services or ports.
`go test -short ./...` skips network integration tests.

## Runtime choices

The native and venv paths use a detached per-command watcher, a Linux
Bubblewrap PID namespace and a child reaper. Command identity, request and
exit evidence use private, fsynced node-local files with exclusive creation.
The target requires a local filesystem and working unprivileged namespaces.
The daemon does not need to be a systemd service. A lost watcher with no
terminal evidence must be reconciled as unknown. The private journal never
belongs in an input or writable job mount.

## Storage and job admission

Manifest and file streams are separate from replicated catalog records.
Automatic copies are authorized before a target fetches a file. Cleanup takes
a replicated protection on the content digest and asks the keeper for a fresh
verification. Interrupted cleanup retains protection until reconciled. The
first-start `when` test protects an upstream running job from later candidates
until the dependent's grant, then releases that protection.

## Resource and restart evidence

The Linux sampler uses NVIDIA driver utilities and /proc. It attributes
observable descendants of locked command watchers by Attempt ID, credits
those measurements once, and keeps unclassified usage in the external
budget. Containers are charged conservatively when attribution is missing.
A real single-card probe on an NVIDIA GeForce RTX 5060 Ti compared the
visible UUID inside a native job with the allocated UUID. Repeat explicitly
with `GDAC_TEST_NVIDIA=1 go test -count=1 -run TestNVIDIAProbe ./integration`.
This probe queries the device and does not train on it.

The runtime checkpoint test trains a tiny CPU regression model and resumes
from init, evaluation and checkpoint boundaries. Final weights match a
continuous run (T11). A separate CLI integration test interrupts real shell
commands on a virtual device and resumes the original training job.

## Endpoint and credential handling

The API uses mutually authenticated HTTPS and JSON. Control-plane replication
uses a separate certificate authority. Offline revocation lists are signed
and distributed by the operator. Tests check accumulation of revoked serials
on both planes, certificate name binding, rejection of node credentials on
operator routes and of unauthorized reads on the transfer route. The
three-node T13 integration also stops the default endpoint and submits
through a surviving endpoint with a repeated request ID.

A two-daemon test corrupts the target copy while a job is paused and checks
that a resume reads the original manifest from the other node. The private
instance collector skips paused jobs, retains their outputs after final
cleanup, and checks outstanding attempts before collecting superseded
instances. A Docker CLI test double checks container reuse, input mounts,
GPU binding mismatch and rejection of stale session closes. It does not
exercise a running engine.
