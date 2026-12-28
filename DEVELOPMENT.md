# GDAC development status

The [design index](docs/design/README.md) links to the specifications and
reviews. The [acceptance plan](docs/design/DESIGN_REVIEW.md#验收计划) defines
the release criteria. This page records what has actually been tested.

| Area | Status |
| --- | --- |
| Scheduling and resource graph | Weighted peak tested against all legal return orders on 254,253 small cases. Release preserves waits in T34 and T36. Offline planner and CLI tested on recovery, multidimensional commitments, priority and GPU matching (T18, T24, T29, T31–36, T38–49, T55–56, T63 scheduling cases). No runtime or cluster in these tests. |
| Job lifecycle, dependencies and command grants | TOML spec validation, request deduplication, deterministic transitions and leader reconciliation tested with synthetic executor evidence. Includes T01, T03, T04, T15, T20–21, T50–54, T58, T60, T64, T66–67 paths. CLI integration covers check, deduplicated submit, pause, resume, finalize, logs and node recovery. |
| Replicated state, authenticated node communication and failover | A three-member embedded etcd test with TLS rejects non-voter connections and checks election, stale term and stale snapshot rejection, persistence of a simulated grant and minority loss of quorum. Separate three-daemon integration test T65 kills the leader, waits for takeover, lets a real shell exit and restarts the original daemon. One launch and authorized finalize verified on loopback with virtual GPU budgets. |
| Execution and supervision | Real Bubblewrap commands, duplicate delivery, explicit termination, adopted descendants, read-only inputs and uv instance reuse across attempts passed on Linux. Docker adapter unverified against a live engine. |
| Package transfer, cleanup and isolated environments | T07 staging, T22 and T30 automatic transfers, T61 repair and T68 retention checks tested. Two-daemon TLS transfer, job input read, deduplication and protected cleanup exercised with a small local package. |
| Terminal client and operations guide | English CLI and TUI, interactive selection, submission and controls. A separate pseudo-terminal smoke test reached a live daemon, switched views and verified terminal restoration on exit. |

## Entry package storage

`v0.1.0-alpha.2` (`26df1f4`) adds [package storage on an Entry](OPERATIONS.md#manage-packages-on-a-worker-or-entry).
The implementation tests used isolated loopback networks, temporary
directories and virtual GPU budgets.

- The shared Worker and Entry tests (T07, T14, T22, T30, T68) exercised
  publication confirmation, digest mismatch, verification, pinning,
  transfer in both directions, unlinking, forgetting and protected
  removal. Access tests covered refusals for a Viewer.
- The laptop test (T10, T22, T30, T68) checked that a dry run identified
  the Entry as a source without scheduling a transfer. When the only
  source went offline the registration survived and the job waited.
  On reconnection the compute voter fetched the input and ran the job.
  The Entry's local client had `none` access. Automatic cleanup retained
  the voter's last trusted copy. A separate transfer went directly from
  the Entry to a Worker. The Entry's storage view contained no jobs.
- A loopback upgrade from `c6cf9ac` kept the node directories and
  certificates. With the new voter the old Entry could relay requests
  but could not receive a copy. After upgrading the Entry and waiting
  for the old session to expire, the transferred bytes matched. A
  duplicate request completed without a new transfer ID. This exercise
  covered one upgrade path on one host.

`go test ./...`, `go test -race ./...`, `go vet ./...`, `make build` and
the terminal test with offline dependency resolution passed.
The integration package took 301.9 s normally and 302.3 s under the race detector. All six
focused integration tests also passed with race instrumentation in
both binaries, including restart, outage and client access scenarios.

```sh
UV_OFFLINE=1 UV_PYTHON_DOWNLOADS=never python3 integration/terminal.py
GDAC_RACE_DAEMONS=1 go test -race ./integration -run 'TestEntry|TestDeviceAccess|TestWorkerStorage|TestWorkerOutage|TestHeartbeatRestart' -count=1
```

## Forgetting a node or a broken replica

See [network forget](OPERATIONS.md#forget-a-permanently-lost-node) and
[package forget](OPERATIONS.md#forget-a-broken-replica). Upgrade voters,
Workers and clients together before using these commands. Older binaries
do not understand the new state fields.

- T78 covers a registration racing with retirement, Admin and voter
  protections, an offline Worker with a running job, dependent jobs,
  restart, repeated confirmation and removal of a lost voting member
  from three voters. Control tests cover paused and preempted jobs,
  outstanding hooks, retained history, catalog locks and late transfer
  results. The HTTP tests reject unauthorized requests.
- T79 exercises both a voting target and a Worker. It checks pinned
  copies, unreadable paths, damage, missing directories, a repair between
  preview and apply, inconclusive Worker reports, retention of the
  manifest identity and recovery of the same version.
- `GDAC_RACE_DAEMONS=1 go test -race ./integration -run 'Forget|TestWorkerStorage|TestDeviceAccess' -count=1`
  passed with race instrumentation in both binaries. `make build` and
  `UV_OFFLINE=1 UV_PYTHON_DOWNLOADS=never python3 integration/terminal.py`
  verified that even `:network forget rent --yes` requires typing
  `forget` in the TUI. A wrong confirmation left the registration intact.
- In an additional two-voter loopback exercise the remaining voter could
  not commit `network forget` alone. The client reported `result_unknown`.
  After recovery both identities were still active. In a separate run a
  Worker retained the damaged file after `package forget --broken --apply`.
  A new job with `--auto-transfer` received and read the correct contents
  from a compute voter and finished successfully.
- A returning Worker using its original directory exited with `node removed
  from network`. The retired ID could not be invited again and a test file
  remained unchanged. The CLI rejected piped confirmation without `--yes`.

The final `go test ./...` and `go test -race ./...` runs passed. The
integration package took 266.6 s and 268.2 s. `go vet ./...` passed.
These runs used temporary directories, loopback TLS and virtual GPU
budgets or voting-only hosts. They did not exercise physical GPUs, rented
machines or an existing deployment.

## Worker packages and environment cleanup

See the [operator walkthrough](OPERATIONS.md#manage-packages-on-a-worker-or-entry) and
[non-voting node authorization rules](docs/design/FILES_AND_ENVIRONMENT.md#非投票节点的文件管理授权).
The interface uses the existing package commands and `node gc NODE`.
Worker paths belong to the named target. The serving voter checks access,
commits a session-bound operation and receives a scoped report. A report
alone cannot publish a version. The catalog keeps the protected copy
locked during deletion. An interrupted deletion is reconciled without
replaying the old grant.

- `go test ./internal/daemon ./cmd/gdac -run 'WorkerStorage|WorkerCleanup|StorageEndpoint|DashboardPublication'`
  checks session changes, receipt scope, repeated reports, lock recovery,
  endpoint conflicts, digest parsing and the dashboard's default refusal
  using test fixtures.
- `GDAC_RACE_DAEMONS=1 go test -race ./integration -run 'TestPreflightTransfersAndStorage|TestWorkerStorage' -count=1`
  passed with race instrumentation in both binaries. T07, T08, T14, T22,
  T30 and T68 cover manifest approval, changes after preview, imports,
  external links, invalidation, manual and automatic transfers, protected
  removal, and instance GC after a job exits. The tests use loopback TLS,
  temporary files, a compute voter and a Worker with virtual GPU budgets.
- `make build` followed by `UV_OFFLINE=1 UV_PYTHON_DOWNLOADS=never python3 integration/terminal.py`
  verified interactive cancellation in the CLI and confirmed publication
  from the TUI, including a final content check.
- A separate four-daemon loopback exercise used two voting-only hosts,
  a compute voter and a Worker. One voting-only host verified the Worker
  replica through the API. The other coordinated its deletion while the
  compute voter held the protected copy. The surviving copy verified after
  removal. No live GPU, remote deployment or rented machine was used.

The full `go test ./...` and `go test -race ./...` runs passed. The integration
package took 234.6 s and 233.8 s respectively. `go vet ./...` passed.

Upgrade all participants together. A Worker handles one filesystem
operation at a time in addition to its normal transfer loop. GC reports
are limited to 64 KiB. If the Worker reports an oversized result after
applying cleanup, check the remaining instances before retrying. Physical
cleanup still requires a protected surviving copy.

## CLI command grouping and endpoint selection

The [command tree](docs/design/TERMINAL.md#命令分层与节点选择) is shared
by the CLI and the TUI command bar. Job actions stay at the top level.
`--via` selects the API endpoint. Command-local `--node` filters results or
names a storage target. Update scripts with the client. Retired spellings
fail before dispatch. See [script migration](OPERATIONS.md#updating-cli-scripts).

`go test ./cmd/gdac ./internal/api -run 'TestRetiredSyntax|TestCommand|TestJSONDiagnostic|TestLostWriteResponse|TestHelp'`
checks migration hints, help paths, completion, confirmation and JSON
diagnostics. The loopback TLS test drops a response after accepting a
write. Only the read-only check fails over to another voter.

A checkout build passed an offline comparison of `help PATH`, `PATH -h`
and `PATH --help` for 31 top-level commands and 34 subcommands. A separate
smoke test rejected 22 retired invocations with empty stdout, a single
`retired_syntax` JSON diagnostic on stderr and an unchanged temporary home.
The offline PTY test exercised the updated dashboard command bar and
membership commands. T07/T68 passed twice on a pair of loopback daemons
with virtual GPU budgets. It waits for the destination replica before
testing pinning, target conflicts, protection against losing the last
managed copy and successful single-replica deletion. No deployment or
physical GPU workload was used for these checks.

The final cutover passed `go test ./...`, `go test -race ./...`,
`go vet ./...` and `make build`. The integration package took 222 s in the
normal run and 217 s in the race run. T72 also checked catalog reads
through an Entry while the test client could not dial a voter directly.
T14 checks separate stdout reports and JSON stderr diagnostics.
T08/T22/T30 verify that reusing a request ID with a changed payload
returns `request_id_conflict` and the original ID.

## Current-network preflight and automation

Run `go test ./cmd/gdac ./internal/control ./integration -run 'TestCheckVerdicts|TestClientOptions|TestPreflight|TestWorkerWaitReasons|TestWorkerOutage|TestVerifyExitStatus'`.
See the [preflight decision](docs/design/FILES_AND_ENVIRONMENT.md#静态预检的时间范围)
and [CLI contract](docs/design/TERMINAL.md#cli-自动化约定).

- T08, T14, T22 and T30 cover local compatibility, missing and invalid
  inputs, multiple sources including an environment package, offline
  sources, disabled policies, and CLI and TOML transfer opt-in. On loopback,
  a compute voter and a Worker had zero jobs and transfers after the
  previews. Submitting the same spec transferred the data and ran a real
  shell command. Replaying the same submission returned the same ID.
- T10, T13 and T65 check the JSON views during a Worker outage, retained
  execution history, reconnection with one attempt and a JSON fetch receipt.
  A separate loopback run requested 32 GiB with 16 GiB on the voter and
  48 GiB on the Worker. The check returned 0 online, 1 with an unconfirmed
  heartbeat, 1 offline and 0 after reconnection. No job was created.
- The CLI tests reject conflicting cleanup and exclusivity options and
  unsupported explicit request IDs. They also verify catalog filtering
  through a voter and immediate completion for an existing copy. The PTY
  smoke test checks the report on a negative verdict. These checks used
  simulated GPU budgets, without a physical GPU workload.

## CLI layout and acknowledgements

See [terminal reports](docs/design/TERMINAL.md#文案与-cli-输出).
Run `go test ./cmd/gdac -run 'TerminalWaits|TerminalReceipts|TerminalInventory|ReportWidths'`.
The tests cover per-node wait reasons, ambiguous job prefixes, hooks with
semicolons, replica identity, terminal escapes, CJK text, wrapping and
compact action results. The redirected text and JSON paths keep the
original reason for scripts.

After `make build`, the offline `python3 integration/terminal.py` check
passed against a local daemon. It checks a real job's waiting reason in
both terminal and redirected output and exercises scrolling with the
long help page. A separate local replay of all 48 top-level commands used
one Compute, one Entry and one Worker over loopback. The two GPU budgets
were simulated (16 and 8 GiB). The replay compared 14 views at 42, 72,
104 and 134 columns, including CLI reports and two TUI startup screens.
It used temporary accounts, dummy workloads and small test packages.

## Node presence and execution readiness

See the [design](docs/design/DESIGN.md#节点在线与算力就绪) and
[terminal behavior](docs/design/TERMINAL.md#信息放在哪里).
Run `go test ./internal/cluster ./integration ./cmd/gdac -run 'Heartbeat|QuorumAndRecovery|WorkerOutage|VotingOnlyMembership|PhoneAndRevocation|JobDiagnostics'`.

- The storage tests check registration and term changes, heartbeat age,
  clock skew and a concurrent scheduling commit. A heartbeat alone does
  not invalidate the registration revision used by a pending commit.
- T10 and T65 restart a voter with a Worker and Entry registration still
  on disk. Their old registrations are unconfirmed, then expire. Starting
  both daemons again restores presence. T65a checks a running Worker's
  allocation survives the unconfirmed and offline stages. T65b checks that
  two voting-only hosts can take over without contributing compute capacity.
- A failing test double for `nvidia-smi` leaves a Compute node online with
  unavailable resources. No physical GPU or driver failure was involved.
- Terminal tests cover CLI filters, JSON fields, stable short output,
  legacy registrations, phone layouts, ambiguous job references and
  exclusive resource requirements. T72 drops previous and in-flight
  command output on loss of access. The offline PTY check used the built
  binaries and a temporary network.

A separate six-daemon loopback replay used two Compute nodes, one Voter,
one Worker and two Entries. GPU budgets were virtual (16, 24 and 40 GiB).
After a 20-second full stop, the first Compute node had relinquished its
lease and five old registrations remained. Sampled counts were as follows.

| Seconds after restart | Registrations | Old sessions | Online | Ready |
| --- | --- | --- | --- | --- |
| 0.47 | 6 | 5 | 0 | 0 |
| 1.10 | 6 | 3 | 3 | 1 |
| 7.60 | 4 | 0 | 4 | 1 |
| 8.39 | 6 | 0 | 4 | 2 |
| 8.55 | 6 | 0 | 6 | 3 |

Every sampled old session was unconfirmed. These timings describe one run.
They do not establish a recovery deadline or a guarantee about WAN latency.
The full `go test ./...`, `GDAC_RACE_DAEMONS=1 go test -race ./...`,
`go vet ./...`, `make build` and offline `integration/terminal.py` checks
passed for this change.

## Waiting reasons and package verification

Run `go test ./internal/control ./integration -run 'TestWaitingReasons|TestMissingPreparation|TestRepairOwnAllocation|TestWorkerWaitReasons|TestVerifyExitStatus'`.

- T08 and T14 use a compute voter and a Worker on loopback. A job pinned
  to the Worker lacks a package there. The CLI tests compare the node and
  version constraints from `check`, `job` and `plan --live`. Synthetic
  control snapshots also cover preparation errors, retry generations and
  an eligible GPU with too little remaining VRAM.
- T61 checks that a suspended job waiting for its locked input reports the
  exact version and retains its original 12 GiB recovery commitment.
- A temporary linked package exercises alias selection, invalidation and
  repair. The CLI tests check nonzero status and JSON output on mismatch,
  and verify that pinning an invalid replica still succeeds. The PTY test
  checks the diagnostic appears once and compares a 32 GiB request against
  a 16 GiB virtual GPU in `jobs`, `job` and `plan --live`.

A separate replay with two compute voters (16 and 24 GiB) and one Worker
(40 GiB) reproduced the overnight scenarios. The 32 GiB request reported
two capacity limits and a missing package on the Worker. A job pinned to
the 24 GiB node showed the combined 28 GiB demand, then started when the
20 GiB job exited. These checks used loopback and virtual GPU budgets.

## Replicated state

Each `compute` and `voter` daemon hosts one embedded etcd voter. The
scheduler competes for a leased key with a compare-and-swap transaction. A commit checks the key's
creation revision, the lease, presence revisions, and the durable record's
modification revision. Workers and entry nodes cannot campaign. A failed RPC leaves
the outcome uncertain. Always reread and identify operations by ID.

Use `go test -v ./internal/cluster` for the loopback cluster test. It creates
temporary certificates and storage, with no permanent services or ports.
`go test -short ./...` skips network integration tests.

## Hostnames and enrollment

Run `go test ./integration -run 'TestHostnameEnrollmentT76|TestVoterIPChangeT77' -count=1`.
Both scenarios passed on Linux with temporary roots, loopback addresses
and real CLI, daemon and embedded etcd processes.

- T76 starts a simulated compute node, enrolls an Entry and two more
  voters with `--my-host localhost`, then restarts all four. It verifies
  the original name in the endpoint certificates and membership, the
  default invitation filename, a failed hint followed by fallback, relay
  access, revocation and a corrected Worker address after a collision.
  Focused tests in `./internal/api` and `./internal/daemon` check that
  an alternate dial target preserves TLS checks, a denial ends the
  attempt and interrupted signing reuses the archived certificate.
- T77 starts three voting-only daemons. Bubblewrap gives the test binaries
  a private hosts file. After shutdown all three names move from
  `127.0.0.2–4` to `127.0.0.12–14`. The test checks the new API listeners,
  quorum and an access change committed before shutdown. Both versions
  include the loopback source address for etcd peer certificate checks.
  No host DNS files were edited.

These tests simulate renumbering across a manual restart. Live DHCP,
public networks, multi-interface routing and automatic listener rebinding
were not tested. The current daemon binds one resolved IP at startup.

## Device access and trusted voting hosts

T71–75 use real local daemons, mTLS, a temporary deployment and simulated
GPU budgets. Run `go test ./integration -run 'TestDeviceAccess|TestWorkerReadAccess|TestRecoveryRotation|TestLiveEnrollment|TestInvitationDelivery' -count=1`.
Tests distinguish service credentials from client access, cover default
Entry enrollment, denials via direct and relayed requests, live promotions
and demotions, cancelled invitations, worker reads and concurrent redemption
of a recovery code. A restart checks that the original Admin remains and
only the replacement code is usable. The existing membership tests use
explicit voting invitations and verify takeover independently of access.
The full suite passed with `GDAC_RACE_DAEMONS=1 go test -race ./...`,
including the CLI and daemon subprocesses. This run used loopback only.
No physical GPU or production network was used for access tests.

Credential format v2 requires a new network. There is no in-place migration
of previously trusted entries. Direct control requests go to voters.
A relay tunnels a second TLS connection to a voter chosen by the client.
A reachable voter is needed for initial relay discovery. Later CLI processes
can use the active Entry addresses saved in the client directory with
`--via`. T72 simulates an unreachable direct voter by changing only the
test client's dial port. The real voter and the relay stay online.
Issuing invitations and completing claims without a preassigned host
require the network's signing authority on an active voting host.
Recovery and access changes need a majority and no signing key.
Revocation lists still require distribution and manual daemon restarts.

## Independent execution and voting roles

`TestWorkerOutageT10T13T65` covers T65a on loopback with two daemons and
simulated GPUs. It enrolls a `worker` without control credentials, checks
denied operator requests, transfers a package, starts a shell and kills the
worker daemon. The sole voter schedules a local job while the disconnected
job retains its allocation. The worker is restarted by the test. The output
counter confirms one launch. Logs, authorized finalize, fetch and retirement
are checked. The job requires a label set through the trusted gateway.
The test also checks that a worker cannot serve edits, that the active
job's label is protected and that the settings survive a worker restart.

`TestVotingOnlyMembership` covers T65b. Two voting-only servers and a worker
join an existing compute voter. After losing the original voter, the remaining
two elect a scheduler and dispatch to the worker, including a separate
`on_failure` command. They serve edits to the worker's backfill setting
while their own compute settings remain unavailable. These tests exercise
real local processes and TLS with simulated GPU resources.

Run `go test ./integration -run 'TestWorkerOutage|TestVotingOnly' -count=1`
to repeat these two scenarios.

## Enrollment and job references

`TestLiveEnrollment` starts with one live compute daemon and an active shell
job. Two compute learners join and are promoted, then an entry node connects.
The test rejects a second claim and unsafe removal, checks that the original
job ran once, stops the original voter and submits through a new endpoint.
A new job reuses the closed name and binds a dependency to the old ID.
The entry node leaves and the majority retires the offline member.
The new Admin can change access while the issuer is unavailable. Moving
only the signing archive to a remaining voter restores issuance and lets
the holder revoke certificates issued before and after the move.
`TestManualService` checks default path selection, duplicate starts and
local shutdown and immediate restart. Both tests use temporary roots and
loopback. A separate static-binary smoke run removed a live second voter,
restarted the remaining voter and verified the retired member stayed removed.
Normal shutdown attempts to revoke its own presence lease within one second.
A crash or failed revocation leaves expiration to the cluster.

The network directory and control record have separate revisions. Job writes
compare both revisions. Retirement checks jobs and transfers against the same
control revision. The membership worker checks the reserved peer URL in
etcd to reconcile lost replies. New voters register after promotion.
Workers and entries skip the voting membership change.
A bootstrap TLS identity can redeem only its own ticket. The signing voter
encrypts each device's service and client keys, stores ciphertext with the
network and supplies the key in the private invitation. The first claimant
persists a retry secret locally. Its digest protects redelivery until the
daemon joins. Removal and certificate revocation remain separate operations.

`gdac snapshot` and live preview use the same scheduling input, including
pre-placement waiting reasons. Integration tests pass an exported snapshot
to the offline planner and exercise ID prefixes, name overrides and pause by
a Unicode name. Receipt replay, dependency binding and name reuse are also
covered in `internal/control/refs_test.go`.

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
and distributed by the signing host administrator. Tests check accumulation of revoked serials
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

## Reproduce validation

```sh
go build -o bin/ ./cmd/...
go test -short ./...
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
```

Use Linux with loopback sockets, Bubblewrap, user namespaces, uv, and
`/usr/bin/python3`. Missing external prerequisites can skip individual tests.
Use `-v` to see skips. `GDAC_RACE_DAEMONS=1 go test -race -count=1 ./integration`
also instruments the subprocess binaries built by the harness. Integration
tests use temporary deployments and real processes. The regular suite uses
virtual GPU budgets. `GDAC_TEST_NVIDIA=1` enables the additional hardware probe.

## Acceptance evidence

The following is a map to the design review, not a claim that every combination
of faults has been reproduced on physical machines. Search for the case ID or
test function in the indicated package. Most scheduler and control cases use
deterministic Go fixtures.

| Design cases | Tests and scope |
| --- | --- |
| T01–05 | control submission, grant, interrupt intent and stop/exit tests. Runtime durable command and executor stale grant tests exercise local evidence. |
| T06–09 | Scheduler memory and deficit tests, lost-card isolation, staged transfer, dependency blocking and independent upload tests. Lost upload receipt is simulated. |
| T10–13 | Embedded quorum loss, three-daemon leader crash with a surviving shell, CPU checkpoint boundaries, and authenticated peer rejection. The failed node restarts manually. |
| T14–17 | Integration check leaves no submitted work. Control tests cover event timing and handoff reload. Runtime tests cover duplicate interrupt delivery. Embedded voters test the election fence. |
| T18–21 | Exclusive and multi-card scheduling, two-voter quorum and separate entry departure, full handoff after snapshot reload and suspension. |
| T22–24 | Automatic transfer trigger, continued borrowing, reservation and shortage fixtures. |
| T25–30 | Restored FIFO, a 72-case priority and permission matrix, pause during handoff, independent shares and copy eligibility. |
| T31–38 | Strict recovery and graph release, an interrupted multi-victim handoff with uncertain evidence after reload, and future RAM and exclusivity checks. |
| T39–49 | Priority-first selection, disruption, indirect protection, hardware matching, multi-card atomicity, best fit and normalized names. |
| T50–54 | Concurrent intents, stale evidence and hook lifecycle tests. Runtime termination is exercised separately. |
| T55–60 | Reservation versus queue, indirect priority, paired hook validation, retryable cancellation, cancel-resume policy and separately authorized hooks. |
| T61–64 | Two-node repair after local corruption, own-claim eligibility, private instance retention, strict queue RAM and reassignment after a known non-start. |
| T65–68 | Actual daemon crash and reload, two-voter loss of quorum, direct executor tests for unused and delivered grants, and live protected cleanup. |
| T69 | `TestClosedAtFinalizeT54T60` and `TestClosedAtCancelT03` advance a virtual clock across failure handling, release, reload and request replay. `TestLegacyClosedAtUnknown` verifies that an old result stays undated. `TestSubmitPauseResumeFinalize` reads `closed_at` through `/v1/status` before and after a real daemon restart on loopback with a virtual GPU. |
| T70 | `TestDescribeJob` and `TestDescribeRejectsInvalidOrClosedEdits` check edits, clearing, replay and unchanged scheduler input. `TestWorkerViewRedaction` checks worker visibility. `TestSubmitPauseResumeFinalize` updates a running job, checks the snapshot, pauses, resumes, closes and restarts the daemon, then searches the preserved description and checks that further edits fail. |
| T71–72 | `TestRoleTopologyAndLegacyDefaults`, `TestDeviceAccessT71T72`, `TestViewerDashboardT72`, `TestWorkerReadAccessT72` and `TestTwoVotersT19T65` cover credential separation, role checks, direct and relayed denials and the membership revision fence. `TestAccessChangedInDashboardT72` distinguishes a disconnect from explicit denial. `TestDashboardCommandHistory`, `TestRevocationStaysOutOfDashboard` and `TestVoterInvitationConfirmation` cover command recall, revocation and voting trust prompts. |
| T73 | `TestRecoveryRotationT73` tests concurrent redemption, persistence, a second rotation and replay rejection. |
| T74 | `TestLiveEnrollment` exercises a manual transfer of signing authority after a membership change. `TestRevocationListsT13` verifies service, client and voting certificate revocation. |
| T75 | `TestInvitationDeliveryT75` checks output preflight, the state after a lost reply, recovery across a signer restart, and rejection after redemption and removal. `TestInvitationReceiptBinding` verifies administrator, key and lifetime checks on both sides of registration. `TestPendingInvitationFileT75` checks exclusive retry access and rejects hard links and symlinks. |

Additional regression tests cover self-displacing `when` conditions, a
displacement earlier in the same scheduling round, status at 100% while a
job is still running, verified output retrieval and refusal to overwrite
an existing destination.

## Additional end-to-end checks

`TestListHeadersAndMenuHints`, `TestEmptyListMessages` and
`TestEmptyJobFilters` exercise simulated terminal frames at 24–120 columns,
including the 24×12 phone layout. They check the aligned scheduler and
recent results, the Jobs divider and inspector, selection-specific key
hints and the distinction between an empty queue and a filtered list.
The local Templates page still offers creation when network access is
read-only or denied. The PTY checks use isolated daemons and virtual GPUs.

The [terminal design guide](docs/design/TERMINAL.md) records the interaction
and reporting rules. Job description tests cover optional TOML, JSON and
UTF-8 limits. The CLI and dashboard share text search, job identity and
editor behavior. `TestDescriptionEditor`, `TestDescriptionDraftGuards` and
`TestDescriptionViews` cover a reused name, invalid edits, preview, request
retries, clearing and Unicode wrapping at 24–125 columns. The PTY test
checks a template override, updates a queued job with both editors and
verifies through a separate client that changes stay local until confirmed.
These checks use synthetic records or isolated loopback daemons with virtual
GPU budgets, without changing an existing installation.

`TestHelpCoversDispatchedCommands` checks the help index against the
command switches in `main.go` and `client.go`, then compares both help
forms for each command. Report tests cover display widths from 32 to 120
columns, Unicode alignment, offline jobs, absent telemetry, template
diagnostics and machine output. The PTY test below also checks terminal
colors, `NO_COLOR`, `TERM=dumb`, JSON, compact reports, local help,
the scheduler preview and the storage and cleanup summaries.

`TestJobViews`, `TestInvalidViewOptions` and `TestListIDsRespectHiddenJobs`
cover scope, state, latest attempt, stable ordering, limits and ID collisions.
The client checks for T69 use a fixed clock to exclude undated, future and
expired closures from the last 24 hours. `TestFleetViews` uses synthetic
online, unavailable and disconnected nodes. It checks that a closed job
holding resources stays visible on its node. `TestDashboardFilter` checks
session-local filters, draft cancellation, text search, custom durations and
layout down to 24×12. No server-side history pruning or pagination is involved.

The loopback PTY test switches from open jobs to all jobs and then to closed
jobs through the filter overlay. It compares the CLI lists, JSON, legacy
single-job alias and rolling totals against the submitted job, checks the
node role and GPU, then scrolls through the node report in the command pane.
An additional loopback run with temporary assertions in the worker outage
and voting-only scenarios verified filtered offline worker and unknown job
queries, retained assignments and the connected/ready counts after failover.
These runs used virtual GPUs. The full Go tests, including a race run with
`GDAC_RACE_DAEMONS=1`, and `go vet ./...` passed.

After building both commands, run `python3 integration/terminal.py`. It
uses a real pseudo-terminal, a temporary loopback deployment, an imported
environment package, uv without third-party dependencies, and a client-side
template. It waits for the first simulated card sample before checking that
the template creates no instance. It exercises both inspectors, JSON views,
job submission and output retrieval. It starts a second client directly in
Overview and checks the 38×32 → 96×24 → 38×32 resize sequence and terminal
restoration. This uses a PTY, without a physical phone or GPU.

An enrolled second client verifies that the dashboard rejects `network recover`
but lets the user recall the command with Up. The test uses a placeholder
and also checks the voting invitation warning before cancelling the prompt.
The test opens a priority prompt as Operator, downgrades that device to
Viewer before confirmation, withdraws access, then restores Operator. It
checks the denial banner, the return of controls in the same TUI session
and the unchanged job priority.

The PTY test reads output through Job actions on a closed job. A second
job exceeds the simulated GPU budget and stays queued. The test edits its
priority and preemption policy from a 38-column terminal and checks both
changes through the CLI. The `TestActionMenu` tests use synthetic jobs to
exercise stable targeting, disabled actions, confirmation prompts, log
navigation and small terminals down to 24×12. They do not stop a real job.

The PTY test also toggles backfill in **Node actions** and reads the setting
through the CLI. `TestActionOverlayCells` and `TestActionOverlayPreservesDashboard`
check live updates, color boundaries, wide characters and restoring the
inspector. `TestNodeActionMenu` exercises the node editor down to 24×12.
`TestActionDescriptions` checks the priority input hint, disabled actions
and live descriptions of job and node settings at 38, 80 and 120 columns.

The PTY test edits a template name and job filter with arrow and Delete
sequences. `TestFilterEditing`, `TestEditorClustersAndScrolling` and
`TestEditingAcrossPrompts` cover filter reuse, cursor movement across CJK
text and emoji, horizontal scrolling, priorities and node labels.

The PTY test runs `:plan --live` and `:gdac node inspect local` from Overview.
At 38 columns it edits a queued job with `:priority`, checks the result
through a separate client and opens JSON output. The TUI receives an
explicit client directory while the environment points elsewhere.
`TestCommand*` and `TestDashboardCommands` exercise quoting, history,
confirmation, output limits, Unicode wrapping, and returning to each tab.
Destructive confirmation tests inspect pending arguments without execution.

At 38 columns the PTY test hands the terminal to a test editor that reads
a line in canonical mode. It saves an invalid draft, repairs it in the
same session, saves a template and runs `:template edit training`.
It checks that the queue stays unchanged until submission from Templates
and verifies the resulting priority and terminal restoration. A separate
CLI PTY run with `vi -u NONE -i NONE -n` created a commented local template
without contacting a server. A separate loopback run with a 1 GiB
virtual card used the same editor from `:new`, saved a queued job by
name, recovered a duplicate-name submission as a local template and
submitted an edited copy through the CLI. Both queued jobs retained
their intended priority.

The PTY test also submits a duplicate job name through both `:new` and
`gdac new`. After each rejection it reopens the draft, checks that the
edited priority survived, changes the name and submits once. The test
checks the final job count and verifies the original template is unchanged.
`TestDraftErrorScroll` checks long diagnostics at 24×12.

`TestJobEditorAndTemplates`, `TestDefaultEditor`, `TestTemplateWriteBoundary`
and `TestFailedSubmissionKeepsDraft` cover offline edits, editor arguments,
failed writes, stale content and source preservation. `TestDashboardEditorFlow`,
`TestDashboardDraftLayout`, `TestJobMenuReuse` and `TestReusedJobPreservesSpec`
exercise editor dispatch, previews from 24 to 141 columns, request reuse,
closed jobs, multiline commands and exact priority values.

`TestNodePolicyRestart` verifies persistent node edits on a virtual device.
`TestDashboardNodeRoles` checks that a worker edit carries its session and
revision, and that the voting-only leader has no compute settings. A separate
loopback PTY smoke run with one voting-only node and one simulated worker
changed worker backfill from the dashboard and displayed the remote start
and finalize logs in the same job menu.
`TestLiveEnrollment` edits a compute node through an entry node and runs a
job matching a new label after leader failover. Control tests cover stale
edits, request replay, protected labels and dependent recovery claims.
The cluster test rejects an edit after the target registration changes.

The dashboard tests in `cmd/gdac/tui_test.go` cover fixed column positions,
selection and scroll boundaries, incremental screen updates, wide Unicode
characters, escaped controls and terminal sizes from 24×12 to 160×36. The
resource tests use synthetic observations to distinguish physical readings
from preview peaks, missing samples and virtual capacity.

`TestMultiCardOverview` renders three compute hosts, five heterogeneous
GPUs, one entry node, four allocations and a queued job from synthetic data.
It checks the shared column for panel counts and the GiB markers over the
memory columns on desktop. It checks line widths with and without
color up to 240 columns. `TestDispatchShareAcrossTime` and
`TestDispatchWindowBoundary` check shared-card counting, changing capacity,
unknown attempts, interrupted observation and clipping to the last minute.
These are client-side tests. No distributed GPU workload is required.

`TestOverviewPanelScrolling` exercises a synthetic 24-card fleet, independent
scrolling, pinned headers, expansion and node loss. `TestOverviewViewportResize`
checks that restoring a panel preserves the scroll position across terminal
sizes. `TestGPUOrdinalsAndBackground` checks zero-based node ordinals and
the default terminal background. The PTY smoke test also switches panels
while expanded and rotates back to the portrait view.

`TestNestedPreemptionT31` launches three actual shell processes on a
simulated 16 GiB device. A (12 GiB) yields to B (14 GiB) which yields to C
(4 GiB). The test observes a 14 GiB peak, exactly one interrupt of A and B
each, and B resuming before A. The scheduler also exercises 32 identical
concurrent allocations, selecting a stable minimum set of 16 victims.

## Operating limits and engineering choices

- Only compute and voter hosts have privileged control access. Trust their
  OS administrators with the network. The system does not tolerate Byzantine
  voters. Entries relay end-to-end TLS to voters. Workers poll voting
  gateways and report evidence for local attempts. They require trusted
  execution and truthful reports. The API accepts bounded requests (256 KiB).
  Worker storage operations require authorization through a voter.
  Network tests used loopback with simulated GPUs. Public WANs and rented
  hosts have not been tested. Operators restart the daemon manually.
- Control state uses a single replicated JSON snapshot and conditional writes.
  This makes grant, wait graph and lifecycle changes atomic. Job history and
  request receipts accumulate. The record must fit the embedded store's
  request limit. Large queues, long retention, archival and rolling upgrades
  have not been load tested. Victim selection can be combinatorial with
  many distinct resource profiles.
- GPU discovery uses NVIDIA tools. CPU and GPU measurements are observations,
  and resource requests are admission budgets. Jobs can exceed their
  declarations. Shared-device throughput, simultaneous physical multi-GPU
  execution and long GPU training have not been validated. The hardware
  check was a single-device UUID query. Native and uv environments ran here.
  No Docker engine was available for a live test.
- Node-local journals use atomic files and fsync. Preserve them across restarts.
  The implementation retains an unresolved claim if it cannot prove whether
  a command ran. Neither a network timeout nor stale utilization releases it.
  Arbitrary external side effects in user scripts require user-level recovery.

## English documentation and runnable examples

The [English site](website/README.md) covers `v0.1.0-alpha.1`
(`c6cf9ac`) and `v0.1.0-alpha.2` (`26df1f4`). The first local pilot
tag was renamed from `v0.1.0` to `v0.1.0-alpha.1` at the same commit.
The original Linux amd64 archive retains its filename and contents.
Its checksum and extracted manifest passed. The [README](README.md),
[operator guide](OPERATIONS.md), [license](LICENSE) and site were
integrated after both snapshots.

After the [Entry storage change](#entry-package-storage), the Book,
command reference and operator guide identify the newer build where
required. The 22 offline documentation tests passed again with both
`c6cf9ac` and `26df1f4`. The site build, link and download checks and
four-width browser review also passed. The integration tests above
cover the transfer itself.

- The Starlight build generated 27 content pages, including 11 Book
  chapters, a separate 404 page and the Pagefind index under `/gdac/`.
  Internal links passed validation. Chromium checked all content pages
  at 360, 390, 888 and 1456 pixels with no page or table overflow. A
  local static preview verified the search dialog, results for five
  terms and sidebar group persistence between chapters.
- The downloadable license, [tldr page](tldr/pages/linux/gdac.md) and
  [skill](skills/gdac/SKILL.md) matched the repository files in the
  development preview and static output. Tealdeer rendered all eight
  examples. The skill passed frontmatter validation. A separate agent
  used it with the packaged CLI to explain both priorities in the
  nested snapshot. This trial used no live network or write access.
- The source build and extracted release each passed 22 offline
  documentation tests. Local template copies validate the job file
  reference and Book examples without executing their commands. The
  lifecycle table covers all 12 states in CLI help. The dependency
  example checks that a required running job cannot be interrupted
  to admit its own dependent (T03–05, T09, T57). Focused Go tests for
  the scheduler, control, domain and runtime packages also passed.
- The command reference test compares the command tables with the packaged
  CLI's help index and all four groups. The T14 migration check for
  `--node desk storage --node rent` verified a nonzero exit, empty stdout,
  `retired_syntax` on JSON stderr and a hint that preserved the target.
- The offline planner tests ran with the extracted release. With
  4 GiB of inference demand, 12 GiB training can resume alongside it. At
  5 GiB only training resumes. In the nested example, priority 6 permits
  both waits and priority 5 ties training, preventing interruption.
- The Book now separates the introductory essay from the training job
  specification. The tagged Go parser accepted the example specification.
  Its project-specific Python commands were not executed.
- Four additional offline planner checks passed with the release and
  the local build. They cover strict nested recovery, distinct peak
  groups for RAM and VRAM, early return after an independent job leaves
  and reuse across a 1 GiB middle allocation. The scheduler tests also
  passed, including the comparison against 254,253 small weighted graphs.
- The placement and queue chapters embed [placement.json](examples/placement.json)
  and [queue.json](examples/queue.json). The CLI in the extracted pilot
  and a source build both passed these cases. They cover GPU sets, preferences,
  priority order, host RAM and backfill
  (T39–40, T44–46, T49, T63). The Go job parser accepted both placement
  fragments in a minimal job. These are offline tests with fictional GPUs.
  With two equally good single-card placements, both the pilot CLI and
  the source build chose `gpu-b` over `gpu-c` even after reversing the
  inventory. The placement order table fit without horizontal scrolling
  at viewport widths of 390, 888 and 1456 pixels.
- The first-job test ran with the release binaries on a private loopback
  node with a simulated 16 GiB GPU and a real shell. Checking the job left the queue
  empty. The job succeeded and its fetched greeting matched the log.
  The page imports the same [job file](examples/hello.toml) as the test.
  The example is created in the temporary directory, so the release does
  not need to ship it. No physical GPU or existing deployment was used.
- All four opt-in loopback exercises passed on both builds. The package
  test imported 1.3.0, changed the source file and retrieved the original
  text. A later check selected 1.4.0 without changing the closed job's
  record. A separate local uv experiment used an isolated environment
  package and fetched the output after collecting the unused instance.
- A real counter yielded 12 GiB of simulated capacity to an 8 GiB job.
  Its two attempts recorded `preempt`, advanced the saved step by one
  and finalized once. Each fetch waits for closure and verified release.
  Model checkpoint recovery still needs a workload-specific test.
- The two-daemon exercise used one voter with an 8 GiB card and a
  nonvoting worker with a 16 GiB card, both simulated on loopback
  (T14, T65a, T71–72). The worker client had no ordinary access.
  A malformed file, a 20 GiB request and a 12 GiB request returned
  check statuses 2, 1 and 0. The 12 GiB job ran on the worker and
  returned its greeting. Resending its request ID after closure
  returned the original job ID with only one job in history.

## Local validation record

The enrollment and job-reference update was checked with temporary roots,
loopback networks and virtual GPU budgets. `make install` was exercised with
a temporary prefix. The physical NVIDIA probe and coverage figures below
are from the earlier baseline. No system service was installed.

| Check | Observed result |
| --- | --- |
| Static build and dependency check | Both Linux amd64 programs built with `CGO_ENABLED=0` and `-trimpath`. `go mod verify` and `go vet ./...` passed. |
| `GDAC_TEST_NVIDIA=1 go test -count=1 ./...` | All packages passed, including the opt-in NVIDIA identity check. |
| `GDAC_RACE_DAEMONS=1 go test -race -count=1 ./...` | All packages passed with the child programs instrumented. This run used virtual GPUs. |
| `python3 integration/terminal.py` | Imported environment, dry run, interactive submission, TTY restoration and fetched output passed with the static binaries. |
| Package-level statement coverage | Scheduler 89.5%, control 81.4%. These figures exclude execution through separately built integration binaries. |
