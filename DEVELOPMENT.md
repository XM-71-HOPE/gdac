# GDAC development status

The [design index](docs/design/README.md) links to the specifications and
reviews. The [acceptance plan](docs/design/DESIGN_REVIEW.md#验收计划) defines
the release criteria. This page records what has actually been tested.

| Area | Status |
| --- | --- |
| Scheduling and resource graph | Weighted peak tested against all legal return orders on 254,253 small cases. Release preserves waits in T34 and T36. Offline planner and CLI tested on recovery, multidimensional commitments, priority and GPU matching (T18, T24, T29, T31–36, T38–49, T55–56, T63 scheduling cases). No runtime or cluster in these tests. |
| Job lifecycle, dependencies and command grants | TOML spec validation, request deduplication, deterministic transitions and leader reconciliation tested with synthetic executor evidence. Includes T01, T03, T04, T15, T20–21, T50–54, T58, T60, T64, T66–67 paths. CLI integration covers check, deduplicated submit, pause, resume, finalize, logs and node recovery. |
| Replicated state, authenticated node communication and failover | A three-member embedded etcd test with TLS rejects non-voter connections and checks election, stale term and stale snapshot rejection, persistence of a simulated grant and minority loss of quorum. Separate three-daemon integration test T65 kills the leader, waits for takeover, lets a real shell exit and restarts the original daemon. One launch and authorized finalize verified on loopback with virtual GPU budgets. |
| Execution and supervision | Real Bubblewrap commands, duplicate delivery, explicit termination, adopted descendants, read-only inputs and uv instance reuse across attempts passed on Linux. See [Beta 1 runtime checks](#beta-1-runtime-checks-and-opt-in-unix-execution-t91t92) for Unix execution. Docker adapter unverified against a live engine. |
| Package transfer, cleanup and isolated environments | T07 staging, T22 and T30 automatic transfers, T61 repair and T68 retention checks tested. Two-daemon TLS transfer, job input read, deduplication and protected cleanup exercised with a small local package. |
| Terminal client and operations guide | English CLI and TUI, interactive selection, submission and controls. A separate pseudo-terminal smoke test reached a live daemon, switched views and verified terminal restoration on exit. |

## Beta 1 release preparation

January 2, 2027. The candidate targets Linux x86-64 and ARM64.
On Fedora, `dpkg --compare-versions` and `rpmdev-vercmp` both placed
`0.1.0~beta.1-1` after `0.1.0~alpha.4-1` and before `0.1.0-1`.
The download names use a hyphen in place of the tilde.

The candidate contains the descriptor and memory fixes below. The
deployment-only SSH adapter is absent. At the morning check, five
of the nine training jobs in the private deployment had succeeded,
one was running and three were waiting. The Entry had rejoined
after its upgrade. The training jobs continued when it went offline.

## Beta 1 follow-up on descriptor handling and job memory (T06b, T91h, T92)

January 2, 2027. Local commits `3212e7d` and `2f67116` address the two
observations in the [second rental test](#autodl-retest-with-a-separate-compatibility-build-t91h-t92).
The backend ran the normal and race suites and `go vet ./...`. The two
integration runs used loopback nodes and took 520.7 and 518.8 seconds.
The final changes to the parser and its tests were also checked in the
command and internal packages, with and without the race detector.

On Linux, five isolated executions with `close_range` denied by a
system call filter confirmed that the child did not inherit the extra
descriptors. Separate tests covered a descriptor above the new soft
limit and rejection of an unverifiable enumeration. Three local runs
with a readable parent and an unreadable child reported a partial PSS.
Replaying the three-job observations retained each 9 GiB reservation
and kept the GPU measurements independent.

An isolated upgrade rehearsal paused a job with the installed Alpha 4
CLI and daemon, started a test build with the same state and resumed
the original job. The exported history recorded one start, one resume
and one finalizer. A separate local transport fixture exercised a
Worker join, package transfer, job and output export. Both rehearsals
used virtual GPU budgets and temporary state. The private forwarding
adapter used for deployment is outside the release tree.

**Live upgrade and GPU check.** The two execution nodes ran a local
build of the Beta 1 candidate with the private forwarding adapter.
On the Compute node, one training job paused at step 11,712 under
Alpha 4. After the upgrade it resumed in its original Bubblewrap
instance with the same job ID. The second attempt passed step 12,000.
A second job returned to the queue without starting a new attempt.

On a rented Linux Worker, a Native job ran under a low-privilege Unix
identity, created a CUDA context on the rented GPU and wrote a result
that the client exported. GDAC reported 238 MiB of GPU memory and
`ram_status=unknown` while the kernel denied access to process PSS.
The job succeeded and released its allocation. The Compute node
reported `ram_status=complete` for its own training process.

The same Worker ran a PyTorch preflight with four managed inputs.
Three replicas arrived via GDAC transfer. A compressed Python tree
arrived via SSH and was imported with the existing package digest.
The job checked the data digests. The kernel denied its attempts to
open existing input files for writing on all four trees. Each of
three model variants trained for 16 steps and reloaded a checkpoint.
The job succeeded and released the GPU. This checks the permissions
of the tested inputs under the job identity. Unix execution still
requires a trusted node and trusted jobs.

The client submitted nine follow-up jobs. Each required the same GPU
as the preflight and the preceding job's success. The first job ran
on that GPU and reproduced the preflight's model and optimizer hashes
at step 8. The other eight waited for their predecessors. The batch
was still running when the check ended.

## Beta 1 runtime checks and opt-in Unix execution (T91–T92)

January 1, 2027. The [runtime contract](docs/design/RUNTIME.md#受限-linux-节点的目标行为)
and [operator guide](website/src/content/docs/guides/runtime-setup.md)
describe the current development build. Native and venv prefer Bubblewrap.
On a trusted node, the local administrator can permit low-privilege Unix
execution. Landlock, a dedicated GPU grant and an initial setup command
are no longer required. The experimental settings below do not opt a
node in.

**Runtime reports.** Compute and Worker daemons check all three built-ins
at startup. A local check can refresh one or all while the daemon runs.
[Loopback tests](integration/runtime_refresh_test.go) changed the result of
a simulated Docker version query and checked that the daemon's environment
determined the result. In a second test Native was unavailable at submission.
Repairing the executable left the job queued. A manual refresh allowed one
successful attempt under real Bubblewrap. Both passed with race-enabled
daemon binaries. [Control tests](internal/control/runtime_test.go) cover
preparation, automatic transfer, handoff, recovery, resolved environment
packages and the boundary between a planned start and an existing grant.

**Unix execution in QEMU.** The following profiles passed twice during
development and once more using the binaries from `make build` on Linux
x86-64. The guest had no external network, no Bubblewrap, no usable Landlock
and no `CAP_SYS_ADMIN` for the test processes.

```sh
GDAC_REPLAY_BIN="$PWD/bin" bash integration/testdata/unix_lab/replay.sh lifecycle gpu limited
```

- The Worker refused the old grant and permission changes while running.
  A local recheck detected missing search permission. Restoring it and
  rechecking updated the voter without a restart. Native and venv ran
  under distinct job identities. Tests covered managed input protection,
  restart, pause, resume, failure hooks and forced termination of a
  detached descendant. After watcher loss, the job stayed in Unknown and kept its allocation.
- With a **simulated** two-card inventory, the jobs received the assigned
  UUIDs in order. Exclusive handoff, preemption and recovery passed.
- Private test keys, node configuration, another job's output and private
  socket were inaccessible. Group-readable neighboring files were
  accessible. Python 3.15.3 ran queues and pools under Native and venv,
  including forkserver and spawn. This setup uses host IPC permissions.

**Regression checks.** `go test ./...`, `go test -race ./...` and
`go vet ./...` passed. The loopback integration suite also passed in
a repeat of `go test -timeout=15m ./...` after the Docker probe was
updated to use the daemon's Docker context. The [two T92 tests](integration/runtime_refresh_test.go) also
passed with `GDAC_RACE_DAEMONS=1`. The optional physical NVIDIA test
remained off. Both executables cross-compiled for Linux ARM64. We ran
the x86-64 builds only.

In `website/`, `npm run check` built the site and passed 32 offline checks.
`npm run test:loopback` passed all nine exercises. Using a separate local
clone, we built each of the four Alpha tags and ran the offline examples
against each CLI. Alpha 1 and 2 passed 29 each, Alpha 3 passed 30 and
Alpha 4 passed 32. The other checks skipped by version. The Alpha 4
loopback run passed eight exercises and skipped the Beta 1 placement
exercise.

### Pre-release review (T92a–b)

The [daemon tests](internal/daemon/runtime_binding_test.go) cover a Native
or venv instance that needs Bubblewrap while the node offers Unix for new
jobs. They also cover a daemon restart with an empty preparation cache.
Refreshing a runtime can't substitute for verifying the inputs. The
[control tests](internal/control/runtime_test.go) check that a preempted job
keeps its reservation and that a grant already issued stays valid.

All three [offline QEMU profiles](integration/testdata/unix_lab/replay.sh)
passed with both the fixture builds and the executables from `make build`.
In the [lifecycle test](integration/unix_lab_test.go) a Unix
job lost access to a parent directory while paused. A simulated Bubblewrap
probe succeeded. The job waited until access was restored and resumed under
its original Unix identity. The storage test interrupted an import after
granting group read access, with a conflicting execution UID in the guest.
On retry the read group was occupied. The import finished with a verified
private copy and left the source permissions unchanged. The conflicting
test IDs are outside the default pool used by the simulated GPU profile.

The [dashboard test](cmd/gdac/tui_command_test.go) checked completion,
help and rejection of local runtime operations before confirmation or
history recording. The two T92 loopback tests passed again with
`GDAC_RACE_DAEMONS=1`. The integrated changes passed `go test ./...`,
`go test -race ./...` and `go vet ./...` with a 15-minute test timeout.
The site built 36 pages and passed 32 offline
checks and nine loopback exercises. This review used no physical GPU.
The AutoDL results below apply to the earlier build identified by digest.

### AutoDL acceptance on the Unix backend (T91h)

On January 1, 2027 we ran nine GDAC jobs on one rented RTX 4080 SUPER.
The container ran Ubuntu 22.04 on Linux 7.0.0-48 with NVIDIA driver
620.85.02. Each test created its own voter and Worker on loopback.
Bubblewrap was absent. The Native checks selected `unix` after local
opt-in. We used ordinary Linux x86-64 binaries built from the working
tree based on `cbf9f00`. The lab build tag applied only to the test
controller. We checked the executable digests again on the rental.

| Executable | SHA-256 |
| --- | --- |
| `gdac` | `292b9f7ce4b8333858d3fe049abf070bd10d8c8eb216aa6a2c9dee2d180b0050` |
| `gdacd` | `b4744fff0f465fb6b95feb47c815487d833338af7e5fe9e6f864b3f8257c5956` |

- [CUDA probe](integration/unix_gpu_lab_test.go). A low-privilege
  command ran a kernel, returned 42 and finalized once. Its device
  UUID matched the allocation and the driver mapping to `/dev/nvidia6`.
  We exported the result, checked the linked input digest and verified
  that the allocation was released.
- [Training fixture](integration/testdata/torch_gpu/README.md). The
  provider installed Python under a private home directory. We staged
  a temporary group-readable Python 3.12.3 environment with PyTorch
  2.12.1+cu130 and used `--python`. We kept the home directory at 0700
  and linked the synthetic trainer. The six jobs covered continuous
  training, manual pause and resume, preemption by an urgent job,
  automatic recovery, cooperative cancellation and forced termination.
  Both resumed runs and the urgent run matched the reference exactly
  on sample order, model parameters and SGD momentum.
- Additional two-job check. In a disposable copy of the fixture we set
  `num_workers=2, multiprocessing_context="spawn"` on the DataLoader
  and ran only the reference and pause cases. After recovery the
  sample IDs ran from 0 through 31 exactly once. Parameters and
  momentum matched that run's uninterrupted reference.

After the tests there were no remaining test processes or GPU compute
clients. The driver reported 1 MiB used, the original idle reading.
We removed the test deployments, executables and private Python copy.
No production network participated. This verifies one physical GPU
and a single CUDA process per job. Cross-host networking, multiple
physical GPUs and a live Docker engine remain unverified by this run.
The rental observations below describe earlier builds.

### AutoDL retest with a separate compatibility build (T91h, T92)

January 2, 2027. The unchanged candidate at `d7f6001` failed the Native
probe on a second container after local Unix opt-in. Both ends of the
reserved UID range could traverse the deployment and run the binary.
On Linux 5.15.0-25 the low-privilege helper's
`close_range(CLOSE_RANGE_CLOEXEC)` returned `EPERM`. The runtime report
didn't distinguish this failure from a directory access problem.

Only the disposable Worker ran an experimental build. It set
`FD_CLOEXEC` on individual descriptors via procfs and `fcntl` when the
bulk operation was unavailable. The test checked standard streams, an
inherited descriptor and one above a lowered soft limit five times on
each machine. This path is still under review. The Voter used the
unchanged candidate. The nodes communicated over SSH loopback forwards
using fresh credentials. A linked CUDA training example transferred
automatically and ran under a separate Unix identity. Exported results
passed the example's CPU reference checks. Requesting a second copy of
the same training prefix completed without another transfer.

The Worker reported one RTX 4080 SUPER with 32,760 MiB and driver
620.73.04. A separate short harness used a 111,164,928-parameter CQA
model, a real training prefix, BF16, fused AdamW and `torch.compile`.
The first compile failed because the temporary Python copy lacked
`Python.h`. Adding the matching headers from the image fixed it.
The test used Python 3.12 and PyTorch 2.12.1+cu130. It did not validate
the experiment's full input set, pinned interpreter or mount checks.

The sharing trial requested 10 GiB VRAM per job. Each job warmed up
for eight steps. All three matched the independent reference weights
and optimizer at step eight. Each window followed two more settling
steps and measured 24 updates per job at 32,768 prediction targets per
update. Aggregate throughput uses the earliest start and latest finish
on the Worker, with CUDA synchronization at both boundaries.

| Concurrent jobs | Total targets/s | Peak sampled device memory |
| ---: | ---: | ---: |
| 1 | 89,311 | 5,962 MiB |
| 2 | 83,099 | 11,919 MiB |
| 3 | 82,928 | 17,876 MiB |

These were single short windows on one card. During the three-job
window, per-job VRAM matched the driver. Each attempt reported zero
measured RAM even though the processes had resident pages. Reading
their `smaps_rollup` returned permission denied. The node still
reported cgroup memory usage.

A separate eight-step job paused after step four and confirmed a
1,334,090,635-byte checkpoint before releasing the GPU. It resumed
on the same card and instance, restored the checkpoint and completed
steps five through eight. All losses and gradient norms matched the
uninterrupted run exactly, as did the final parameter and AdamW hashes.
All attempts released. Both temporary daemons were stopped, the rental
test directory was removed and the GPU returned to 1 MiB idle.

## Single-GPU training rehearsal (T91h)

**Rental preflight, January 1, 2027.** A new Ubuntu 22.04 container
reported one idle RTX 4080 SUPER on Linux `5.15.0-208-generic`.
The full UUID matched the driver entry for device minor 1. The driver
reported 1 MiB used and no compute processes. Two direct Landlock ABI
queries returned `ENOSYS`. Separate user and mount namespace probes
with `unshare` both returned `EPERM`. Bubblewrap was absent. This
instance could use neither Native isolation path. We stopped before
uploading the kit, changing permissions or starting a daemon. No CUDA
or training result came from this instance. The [earlier rental](#autodl-retest-with-local-setup-and-one-gpu)
reported ABI 8 with the same GPU model.

A second new instance with a different GPU UUID and device minor 3
reported the same kernel and NVIDIA driver `620.85.02`. Its card was
also idle. The ABI query returned `ENOSYS` and both namespace probes
returned `EPERM` again. We stopped at preflight on both machines.
Neither probe exercised CUDA or established a driver version requirement.

The [local GPU grant](#native-unix-worker-with-an-explicitly-approved-nvidia-gpu)
in `22f0130` supersedes the CPU-only Unix limit in the `4df2ebe`
packaging rehearsal. The [training fixture](integration/testdata/torch_gpu/README.md)
uses the ordinary CLI and daemon. The GPU mode requires a disposable
physical Worker, separate local permissions and an explicit full UUID.

We ran CPU mode on x86-64 in a private Bubblewrap environment with
loopback only, virtual GPU capacity and no physical devices passed
through. A voter and Worker linked the same trainer and Python 3.13
tree as read-only inputs. The test supplied PyTorch 2.11.0+cu130
and its libraries separately through read-only paths. All tensor
operations used the CPU. Constructing the SGD optimizer initially
failed when Python couldn't resolve a username. Setting
`TORCHINDUCTOR_CACHE_DIR` under `GDAC_TMP` let the training run finish.

Six jobs exercised uninterrupted training, manual pause, preemption,
the higher-priority job, cooperative cancel and forced termination.
Both resumed runs matched the reference sample order, parameters and
momentum buffers. Each successful job finalized once. The other two
skipped finalization. The test checked release and removal of the
allocation before accepting the result. This does not establish
physical GPU access, CUDA loading, driver cleanup or cross-host routing.

We checked the setup guide, command reference and Skill against the
same Go sources. All 32 offline checks and nine loopback exercises
passed. The virtual Worker refused a dedicated GPU grant and created
neither policy file. The CUDA TOML example was parsed only. Two initial
workload examples failed during daemon startup. Two full reruns using
`GDAC_TEST_PORT=42670` passed. The first run did not preserve the daemon
log, so its cause remains unconfirmed. The site built 36 pages. Internal
links, sitemap, downloads and the Skill format passed validation.

## Beta 1 candidate checks

The [Unix GPU review](docs/design/BETA_1_REVIEW.md#unix-gpu-接入评估)
tracks what remains after the single-card trial. The backend reviewer
ran seven focused tests at `e02f1bf` in each of three build configurations
(ordinary, lab only and both lab tags). All 21 passed. These are local
tests. Only the [separate rental trial](#autodl-retest-with-local-setup-and-one-gpu)
used a physical GPU. Release builds exclude both lab tags.

With the updated CLI help, template and Python handoff test, both
`go test -count=1 -timeout=25m ./...` and its `-race` run passed 327
top-level tests each, including 46 integration tests. Both skipped only
`TestNVIDIAProbe`. The integration tests used temporary deployments,
loopback networking and simulated GPU budgets. The Native and venv
cases in T91d ran real Python processes under Bubblewrap. Go formatting
checks and `go vet ./...` passed with Go 1.27.5 on Linux x86-64.

The updated examples passed against each Alpha release on Linux x86-64.
The offline suite passed 28, 28, 29 and 31 applicable checks, respectively.
On loopback, 5, 5, 7 and 8 exercises passed. We also ran all 31 offline
checks against the Alpha 4 ARM64 archive under QEMU user emulation.
The site build checked 36 pages, internal links and the downloadable
Skill, host policy, license and 16 tldr pages.

The [release procedure](CONTRIBUTING.md#prepare-a-release) uses an
isolated tag for rehearsal. The candidate's local `VERIFICATION.md`
records the exact revision and package checks separately from the
[earlier rehearsal](#beta-1-rehearsal). Set `GDAC_REPLAY_BIN` to test
the extracted executables in the CPU guests. We verified that a missing
executable stops the replay before the first guest boots.

## Local runtime setup for Beta 1 (T91d–T91g)

We exercised the [setup guide](website/src/content/docs/guides/runtime-setup.md)
with the development CLI and daemon together in a temporary checkout.
We used synthetic data and loopback networks. These checks didn't use a
rental, physical GPUs, a production deployment or any real credentials.

- **Default backend.** After joining a Worker with client access `none`,
  we ran `gdac --json runtime setup native` twice, once with an explicit
  node directory. Both reported `bubblewrap` with `unix_allowed` and
  `changed` false. The daemon was still stopped. The command rejected
  `--via` and left no Unix policy. After startup we checked that the
  example didn't enter the queue until submission and that its exported
  file identified the Worker. See [the two-node test](website/tests/network.mjs).
- **Restricted backend.** We booted a disposable VM with no external
  network, no Bubblewrap and Landlock ABI 11. One run unexpectedly had
  a private mount, so we excluded it from the restricted results. We
  pinned the VM launcher to its OS thread and checked in the child
  that `CAP_SYS_ADMIN` was absent from both `CapEff` and `CapBnd`.
  The local check rejected missing authorization. Opt-in failed on a
  private parent directory and left the policy file absent. With search
  permission on the fixture directories, setup selected `unix-landlock`
  and `private-sockets`. The first opt-in reported a change. Repeating
  it, checking with and without `--dir`, and trying to replace the pool
  left the policy bytes intact. The last operation returned an error.
- **Execution.** A simulated Compute node in that VM ran a real CPU
  command as UID 45101. It couldn't read the synthetic SSH marker or
  the VM's shared memory marker and didn't inherit `SSH_AUTH_SOCK`.
  We waited for release and compared the exported ID and greeting.
  Separate local Native and venv tests on Bubblewrap checked that
  declared inputs were readable while a dummy home and agent socket
  stayed outside the job.
- **Independent VM replay.** We ran all three profiles of
  [the replay script](integration/testdata/unix_lab/replay.sh) on the
  combined sources. All three guests
  passed. The restricted guest had neither capability bit set. The other
  two had both set. The first two verified distinct UIDs, private socket
  boundaries, an acknowledged interrupt and a fresh attempt. Both could
  use loopback TCP. Only the private mount supported Python queues and
  pools. The lifecycle guest retained the allocation after watcher loss.
  The [replay instructions](docs/design/RUNTIME_IPC.md#复验与接入条件)
  describe the fixture and its prerequisites.
- **Python workloads.** With offline uv and race-instrumented daemons,
  both T91d cases passed. In a separate network namespace we ran the
  T91f PyTorch CPU comparison with Bubblewrap. Two jobs overlapped with
  six processes. After a forced stop the other three processes continued.
  We paused and resumed that job and compared all 32 samples and the
  final parameter with the uninterrupted control. Finalization ran once.
- **Documentation.** The offline suites passed 28, 28, 29 and 31
  applicable tests on Alpha 1 through Alpha 4, respectively. The
  development build passed 31 offline and nine loopback tests.
  The PTY suite passed with a temporary deployment and offline uv.
  We built 36 site pages, validated links and the sitemap, compared
  downloads with the Skill, host policy, license and 16 tldr pages,
  and checked the Skill's front matter.
- **Integration.** The earlier combined snapshot passed full regular
  and race suites with offline dependencies. We passed
  `GOFLAGS=-buildvcs=false` to the nested builds because this snapshot
  had no Git metadata. After the ID mapping changes, we repeated the
  focused race tests, VM checks and documentation exercises. The
  [backend results](#consolidated-replay-and-local-checks) cover the
  final backend revision separately. After fast-forwarding the local
  Beta branch to `e02f1bf`, we ran vet and rebuilt the untagged client
  and daemon and the tagged integration test binary. All three matched
  the independently tested guest executables byte for byte.

## AutoDL retest with local setup and one GPU

On January 1, 2027 we ran two separate loopback networks on one rented
x86-64 container with an idle RTX 4080 SUPER. Both used a temporary voter,
a Worker and synthetic inputs. Linux 7.0.0-48 reported Landlock ABI 8.
The test process lacked `CAP_SYS_ADMIN` in both its effective and bounding
sets. We verified the uploaded files against their SHA-256 manifests.

**Regular development build, CPU only (T91g and lifecycle checks).**
We used the untagged client and daemon from the local verification above.
The first setup probe failed before submission because UID 45101 couldn't
traverse the private directory holding the executables. We granted search
permission on the two temporary binary directories only. Setup then
selected `unix-landlock` and `private-sockets`. Repeating setup left the
configuration unchanged.

The [Native lab](integration/unix_lab_test.go) passed in 31.66 s with
`GDAC_UNIX_NATIVE_EXTENDED=1` and `GDAC_UNIX_LAB_IPC=private-sockets`.
The GPU budget was virtual. Job `248f3335337d78eeea7a85af87e79acb` ran
once as UID 45101, finalized and released its allocation. The exported
bytes and linked input digest matched. Additional jobs verified the
following behavior.

- Two distinct UIDs could read their respective declared inputs. Neither
  could append to its group-writable file or read the other file. An
  inaccessible directory and a GPU request both failed before dispatch.
- A job survived a Worker restart, paused and resumed under the same UID
  with fresh scratch. The failure hook ran under its job's UID. Forced
  termination reaped a detached child before release.
- After losing its watcher, a job remained unknown across Worker restart.
  Its allocation stayed in place and the command ran only once.

**Experimental build, physical GPU (part of T91b).** The three Go
executables and C source matched an independent rebuild and source
comparison from `e02f1bf` with both [lab tags](#physical-gpu-acceptance-candidate).
We compiled the [CUDA fixture](integration/testdata/unix_cuda.c) against
the guest's glibc 2.35 before submission. The physical lab uses its own
test policy. The regular build's `--allow-unix` cannot enable this path.

`TestUnixPhysicalWorkerLab` in `cbf9f00:integration/unix_gpu_legacy_lab_test.go` passed in
5.83 s. Job `f1361448a1df6402f996381c82c837fe` ran once as UID 45101.
The assigned UUID, CUDA UUID and kernel mapping agreed on `/dev/nvidia1`.
The export contained 42 and the finalization marker. The input digest
was unchanged. The attempt released and its allocation cleared. GDAC's
external VRAM samples were 480 MiB before and after. `nvidia-smi` reported
1 MiB used both times and no remaining compute process. We removed both
uploads and verified that no test process or deployment remained.

The image lacked `/usr/bin/python3`, so the Python IPC and venv tests
remain local results. This run didn't cover a second physical card,
CUDA children, training, cross-host communication or a production network.

## Beta 1 rehearsal

This earlier rehearsal preceded the local runtime setup work. The
integration branch combined
first-start GPU placement (T90–T90b), container memory accounting (T06a,
T06b) and expandable terminal details. It used the default execution path.

- The integrated Go sources passed `go vet ./...`, the formatting check,
  and uncached regular and race runs with a 25-minute package timeout.
  Each run passed 310 top-level tests including 45 integration tests.
  The opt-in NVIDIA probe was skipped. The standalone PTY test passed
  on loopback with virtual GPUs and an offline uv environment.
- The site build checked 35 pages, internal links, downloadable skill
  files and all 16 tldr pages. The GDAC skill passed structural validation.
  The new loopback case checks the reference's comparison job using a
  closed job's ID. It checks that preflight leaves the queue unchanged
  and compares the actual node and GPU IDs after both jobs finish.
- We tested commands against each tagged Alpha revision and a disposable
  Beta 1 build. Counts below exclude scenarios that require a later
  version. Each loopback test used a private deployment and simulated
  GPU capacity. The shell commands, file operations and daemons were real.

| Build | Offline checks passed / applicable | Loopback exercises passed / applicable |
| --- | --- | --- |
| Alpha 1 | 26/26 | 4/4 |
| Alpha 2 | 26/26 | 4/4 |
| Alpha 3 | 27/27 | 6/6 |
| Alpha 4 | 29/29 | 7/7 |
| Beta 1 rehearsal | 29/29 | 8/8 |

A disposable clone with no remote carried the rehearsal tag.
`make release` produced Linux amd64 and arm64 DEBs, RPMs and portable
archives, plus the source archive. The outer checksums, both inner
manifests and binary comparisons after extraction passed. Debian and RPM
version comparisons placed Beta 1 after Alpha 4 and before the stable
version. We ran the amd64 archive locally. The arm64 binaries were
cross-compiled and inspected only. No package was installed.

## AutoDL isolation experiments

The first probes on rented Linux containers used synthetic files and temporary
numeric identities without a daemon or network. The subsequent
[Native CPU job](#native-cpu-job-on-autodl) used an experimental build.
The Alpha releases still require Bubblewrap for Native and venv.

- A 5.15 kernel returned `ENOSYS` when queried for the Landlock ABI. A second
  host running 7.0 reported ABI 8 both with and without a GPU. Both hosts
  rejected the Bubblewrap namespace probe. On the second host, an unprivileged
  process allocated and freed 1 MiB on a physical GPU **without** a Landlock
  policy. A [later trial](#single-gpu-trial-with-exec-on-autodl)
  exercised CUDA under the experimental policy.
- In CPU-only mode on the second host, two real shell jobs with distinct UIDs
  read one shared input. A simulated interrupt used a file in the first job's
  temporary directory. A fresh shell recovered its saved state and private
  environment marker with a new temporary directory. A subreaper waited for
  a detached child after the foreground shell exited and collected its exit
  status of 23. The [later Worker tests](#autodl-retest-with-local-setup-and-one-gpu)
  covered forced termination and watcher loss.
- With Landlock signal scoping enabled, a signal permission check (`kill(pid, 0)`)
  failed across two independently created domains with the same UID. It passed
  in a shared domain. No signal was sent.
- A group-writable input reached through a symlink allowed writes before
  confinement. Under the policy, reading succeeded and opening for write,
  truncating, creating, renaming and deleting files failed. The filesystem
  still reported a writable mount. A public fixture outside the allowed
  paths could still be inspected with `stat`, but opening it for read failed.
- The job UID could not traverse the real data disk path under `/root`.
  In a temporary replica of the directory layout, granting a group search
  permission on the parent allowed absolute paths to work after `cd`. It
  also made a known, publicly readable sibling accessible until Landlock
  restricted access. The actual parent permissions were left unchanged.
- The standalone Go prototype ran a first session for start and
  interrupt, then a second for resume, finalize and a separate failure
  exercise. It passed locally on ABI 11 and three times on the rented
  ABI 8 host. A second version checked a pre-existing thread, inherited
  descriptors and a lost session manager. On the rental, two disposable
  unprivileged identities ran both the self-test and a shared-input test
  in succession. Each saw the same device and inode and could write its
  own scratch and outputs. Opening the other identity's private directory
  failed. In both runs a detached test shell outlived the manager.
  The observer reaped it with status 23 only after closing a test pipe.
  Temporary files were removed. No production grant, real input, driver
  under confinement or recovery after loss of the observer was tested.

## Local Landlock path and dispatch experiments

On January 1, 2027, a non-root Linux process on the development machine
tested four temporary directory layouts under Landlock ABI 11. Each ran
five times with synthetic files. The parent changed the search permission
on a disposable ancestor after the child entered the working directory.
This simulated a permission boundary under one UID. No host account,
external dataset or real node directory was changed.

- Without search permission, relative reads and writes from the working
  directory worked. Python 3.15.3 tried to open a relative script by its
  absolute path and failed. After changing directories, the absolute GDAC
  paths also failed in the test process and its child shell.
- With a searchable ancestor, the same script and absolute paths worked.
  A sibling readable by the unrestricted observer was denied to the job.
  An accessible session outside the private tree could read a same-mount
  hard link but could not follow a symlink through the private ancestor.
  A separate cross-mount hard-link check returned `EXDEV`. A fully
  accessible fixture worked with either kind of link. All four layouts
  denied writes through the input hard link.
- A separate, disposable build of `ddacc7d` used the policy from `969eb1b`
  adapted to one fixed CPU script. A local voter enrolled a virtual Worker
  over loopback. The Worker linked a synthetic package with an expected
  digest. Three runs passed after fixing a newline in the test data.
  Each checked that `check` left the queue empty, submitted one job, saw
  one successful attempt and release, verified the original input digest
  and checked the exported result. The script changed directories, ran a
  child shell and checked that input writes and sibling reads failed.

These were local runs with one Unix identity, real CLI and daemon processes,
and virtual hardware. The Worker name `rented` was a test label. AutoDL,
cross-host networking, separate job identities, GPU access, general command
execution and forced termination were outside this test. The shipping
Runtime still uses Bubblewrap. See the [layout review](docs/design/BETA_1_REVIEW.md#工作目录与输入路径).

## Native Worker in a disposable VM

The backend's `feature/native-unix-landlock` experiment used source tree
`23d8679cb7dacc3972375d6ea2fff4ffd9cce13d` based on `ddacc7d`.
In a local QEMU guest, `TestUnixWorkerLab` ran a voter and Worker over
loopback with virtual hardware. A Native CPU job ran as UID/GID 45101.
It read a linked input, failed to append to it, and could not read an
undeclared sibling even though the read group had access. A child
shell wrote the result after a directory change. The test checked
`finalize`, the exported bytes and the original package digest.

The first run exposed a timing assumption in the test. An attempt's
release can precede removal of its allocation. The passing run waited
for both. This covers a single attempt and one job identity.

A separate build from the frozen tree produced three static Linux amd64
programs (`gdac`, `gdacd` and the integration test binary) using the
`gdac_landlock_lab` build tag. The archive and its contents passed checksum
checks. Without explicit lab opt-in the test skipped as intended. The
fixture needs a disposable environment, a controller able to switch
identities, dedicated UID/GID pairs 45101–45116, read group 45120 and
Landlock ABI 8 or newer. This build excludes GPU jobs and venv preparation
on the Unix path.

## Native CPU job on AutoDL

On January 1, 2027 we ran the same frozen tree (`23d8679c`) in a rented
x86-64 container without a GPU. Linux 7.0 reported Landlock ABI 8 and a
2 GiB cgroup memory limit. We checked the test identities for conflicts
and verified both the archive and its extracted files. A privileged test
controller launched a temporary voter and Worker on loopback. Only the
hardware budget was simulated.

`TestUnixWorkerLab` passed in 5.18 seconds. The test linked synthetic
input on the Worker with an expected digest. Preflight reported the
catalog match, left file and environment access unverified and queued
nothing. Job `c2b4d97deacea5e84d1a5f67fc0f1761` ran once as UID/GID
45101. The job read the declared file and failed to append to it. A
known sibling path passed `test -f`, but neither the job nor its child
could read that file. After a directory change the child copied the
expected data from scratch to the output directory.

The job succeeded, the attempt was released and the allocation cleared.
`job export` returned exactly `linked\nw\nfinalized\n`. The linked
package still matched its digest. We found no remaining test processes
or fixture directories and removed the uploaded archive and binaries.
No software was installed. This CPU run did not cover cross-host connectivity,
CUDA, venv preparation on the rental or production enrollment.

## Preparing the physical GPU check

We built a separate test archive from source tree
`9b9551c8e06df16b961bc21a5c30208165fba746` with both
`gdac_landlock_lab` and `gdac_landlock_gpu`. The physical gate and
NVIDIA mapping unit tests passed on synthetic inputs. The CUDA Driver
API helper compiled locally. The archive includes its C source for
compilation against the rental's libc. The physical integration test
skipped without the two explicit lab settings. No GPU ran this build
during these checks.

The fixture requests one GPU. It checks direct device opens independently
of `CUDA_VISIBLE_DEVICES`, compares the device UUID reported by CUDA with
the assignment, and expects a kernel result of 42. It also checks the
export, input digest, release and a fresh VRAM sample. A single exposed
device leaves denial of access to other cards untested.

## First physical GPU attempts on AutoDL

We tested source tree `9b9551c8` (the code in `d04b4f6`) on January 1,
2027, with an idle RTX 4080 SUPER, driver 620.85.02 and Landlock ABI 8.
The container exposed one GPU. Its visible index was 0 and its character
device was `/dev/nvidia2`. The UUID in the approved attempt matched the
driver's mapping for minor 2. The voter and Worker ran on loopback.

- The original test reached the driver after opening the device, then
  failed at `cuInit(0)` with error 2. The attempt closed and released.
  Samples before and after the test both showed 1 MiB in use.
- A second job logged denied file opens in the synthetic CUDA program.
  A temporary diagnostic build allowed read access to three additional
  system files (`/proc/sys/vm/mmap_min_addr`, `/proc/devices` and
  `/sys/devices/system/memory/block_size_bytes`). A third job still
  failed at initialization. Reads of the process's own `maps`, `status`
  and a thread's `comm` returned EACCES. These observations alone do
  not establish which reads the driver requires.

All three tests used a fresh private deployment, a linked synthetic
package and a single submission each. None ran the CUDA kernel.

## Single GPU trial with exec on AutoDL

On January 1, 2027, experimental source tree `d285457c` ran
`TestUnixPhysicalWorkerLab` twice on the same RTX 4080 SUPER. The launcher
allowed the command to open its own memory map and kept the same PID
through the shell and the program's `exec`. A separate process tracked
exit. The three extra system files from the diagnostic build were no
longer on the allowlist.

| Synthetic job | CUDA fixture | Elapsed |
| --- | --- | --- |
| `05d86f1bbfa0d472ae2aa8879b776c45` | Updated test program | 5.21 s |
| `99fb0c4b2add98a5ce65b47a18dcdb94` | Original program rebuilt without diagnostics | 5.09 s |

Each job ran once as UID/GID 45101. CUDA reported the assigned UUID
and the device matched minor 2. A PTX kernel added 20 and 22. We verified
42 and the finalization marker in the export, checked the linked input
digest and waited for both release and removal of the allocation.
The before and after samples matched for each tool, 480 MiB of external
usage in GDAC and 1 MiB of used memory in `nvidia-smi`. These counters
measure different things. The test processes and temporary files were
gone after cleanup.

This covers one Native command on a single visible GPU with a voter
and Worker on loopback (part of T91b). It does not cover a second GPU,
CUDA in child processes, a venv on the rental or communication between
hosts. The [subsequent hardware run](#autodl-retest-with-local-setup-and-one-gpu)
included the launch framing change (T91a). No experimental build joined
a production network.

## Python process checks

A disposable test based on `TestUnixCommandProcScope` in source tree
`580fa65a` ran Python 3.15.3 with `-ISB` under Landlock ABI 11. It used
a read-only script directory, writable scratch and output directories,
and the launcher's per-process rule for `maps`. No GPU, driver, identity
switch or daemon participated in this local test.

- Across ten repetitions the interpreter and a thread could open the
  interpreter's own `maps`. A subprocess, a `fork` child and a `spawn`
  child could each open the script and write a result after a directory
  change. Each was denied access to its own `maps`. Both multiprocessing
  children sent a result over a pipe. Withheld authorization did not
  start the script.
- On this interpreter the default method was `forkserver`. The first
  attempt hit the Unix socket path length limit. With a shorter path,
  the listener failed at `bind` with EACCES. Five repeats confirmed
  the default launch failure. Direct socket creation and construction
  of a `spawn` context's `Queue` were also denied. Without the experimental
  policy, all three start methods exchanged a value over a queue.

Passing a pipe test alone leaves the application's pool, queue and GPU
initialization unverified. See the [acceptance plan](docs/design/BETA_1_REVIEW.md#分阶段验收).

The backend reproduced both restrictions in real Native and venv
sessions in a disposable VM. The Worker used virtual hardware. Python
built a socket name longer than the limit under a 103–104 byte scratch
path. Binding a short name there still returned EACCES. In separate
checks, `spawn` with `Pool` or `SimpleQueue` failed at lock creation.
The Worker fixture in `1773a57` checks the start methods and socket
denials. The lock checks used a separate temporary fixture. Both
commits in this series remain on `feature/native-unix-landlock`.

## Beta 1 regression coverage (T91–T91c)

The Unix launch fix in `aa4782c` separates each command from its
authorization byte. With the old encoding, a command of exactly 512
bytes left a newline in front of that byte. The backend tested short
reads, coalesced writes, invalid lengths and truncated commands. In a
VM, three jobs with simulated GPU devices returned 0, 127 and 37.
Text resembling a start or exit receipt did not change the recorded
outcome. A detached child finished before release. The backend reported
320 passing tests in each of the regular and race suites, including 45
integration tests. The physical NVIDIA probe was skipped.

For a cross-check, a temporary tree combined the code in `aa4782c`
with the new CLI help and job template. `go vet ./...` passed. Regular
and race tests passed for `./cmd/...` and `./internal/...`. The Unix
runtime tests passed 20 repetitions with both lab tags enabled. Eight
integration cases passed with local daemons and virtual devices. They
covered pause and finalize, leader loss, preemption, independent dispatch
during handoff, first-start GPU binding, restart and resume, an offline
hook and Worker publication. This run used the ordinary Bubblewrap
path for the integration cases.

The documentation harness now checks the last attempt for release and
uncertainty and the job for a remaining allocation before export. Two
offline tests exercise intermediate reports. A loopback job propagates
exit 23 from a child, runs `on_failure` once and exports the diagnostic
without running `finalize`. The Worker guide also runs a one-process
Python pool on Alpha 4 and later and checks the exported process IDs.

| Local build | Offline checks passed / applicable | Loopback exercises passed / applicable |
| --- | --- | --- |
| Alpha 1 | 28/28 | 5/5 |
| Alpha 2 | 28/28 | 5/5 |
| Alpha 3 | 29/29 | 7/7 |
| Alpha 4 | 31/31 | 8/8 |
| Development based on `ddacc7d` | 31/31 | 9/9 |
| Temporary combination with `aa4782c` | 31/31 | 9/9 |

The website built 35 pages. Internal links, the sitemap, the
downloadable Skill and all 16 tldr pages passed their checks. The
Skill also passed structural validation. These runs used disposable
local directories. They did not access a rental or a live network.

## Python IPC and pause (T91d)

On January 1, 2027, [the Python handoff test](integration/python_handoff_test.go)
ran on the regular Bubblewrap path with local daemons, synthetic linked
code and a virtual node. Native and venv each ran a CPU job. The first
attempt checked a `forkserver` queue and pool. The interrupt command
connected to the main command's Unix socket under `GDAC_TMP` and received
an acknowledgement after the checkpoint was written. The second attempt
found neither the old socket nor the scratch marker, read 17 from the
checkpoint and tested a `spawn` queue and pool. The export contained 18
and one finalization marker.

Both environments passed one regular run and two race runs with
`GDAC_RACE_DAEMONS=1`. The initial test draft used a string in place of
a package requirement table. Submission failed before execution. The
corrected fixture uses a name and version and creates a fresh deployment
per runtime. `go vet ./...` passed. The updated website built all 35 pages.
The link, download, Skill and 31 offline checks passed after copying
`examples/` into the temporary build used by the planner tests.

### Restricted worker controls (T91e)

The [IPC review](docs/design/RUNTIME_IPC.md) separates these experiments
from the regular runtime tests. A disposable local harness applied
Landlock inside fresh Bubblewrap mounts with no host shared memory or
network. Five runs of 25 configurations produced the same results on
Linux 7.3.9, ABI 11 and CPython 3.15.3. Enabling socket creation in the
short scratch directory let a `forkserver` child reply over a pipe.
The pool also needed named semaphores. With a private tmpfs, file
creation, removal, read and write sufficed for the tested locks and
queues. The separate SharedMemory check required truncation too.

The backend recorded the guest experiments in `dbea556`. We verified
the associated replay archive and ran its combined script from a fresh
archive of `1773a57`. QEMU used no network adapter, physical GPU or host
shares. All three Python cases and all three cross-job cases passed,
including the expected denials. The original guest shared memory marker
remained in place in every case. The second job could not connect to
the first. An interrupt in a separate filesystem domain needed socket
lookup permission under that attempt's scratch directory.

The guest used one ABI 11 kernel for the ABI 8 and 9 rights-mask
comparison. Only the ABI 8 mask allowed connections to a public test
socket. Neither this comparison nor the private mount test ran on the
rental. The production runtime, access policy and deployment are unchanged.

### PyTorch worker controls (T91f)

On January 1, 2027, we ran three complementary experiments. The
[acceptance notes](docs/design/RUNTIME_IPC.md) explain which capabilities
still need to work together on a restricted Worker.

- We checked the two-root archive from the backend research commit
  `46ea1cd` and rebuilt it in a disposable QEMU guest with no network or
  host shares. Two independent UIDs concurrently ran CPython 3.15.3
  processes, queues and pools with both forkserver and spawn. Each had
  an ordinary directory at `/dev/shm`. There were no mount or namespace
  setup calls. The trusted launcher needed SYS_CHROOT, SETUID and SETGID.
  Removing SYS_CHROOT gave EPERM. The public socket was reachable before
  changing root and absent afterwards. Landlock denied an in-root test
  file. The guest used an ABI 8 rights mask on an ABI 11 kernel. It did
  not run GDAC, PyTorch or GPU code.
- A separate local Bubblewrap fixture supplied the filesystem view.
  Under Landlock, CPython 3.13.17 and PyTorch 2.11.0+cu130 ran on CPU
  without procfs. Two DataLoader workers returned all 16 synthetic
  samples in order, with a sum of squares of 1240. All 18 combinations
  and repetitions passed (Btrfs and tmpfs, three start methods, three
  runs each). Denying shared storage prevented SemLock creation. Allowing
  ordinary file operations without truncation failed on tensor storage
  resizing. We removed ten empty files left in three private test
  directories by that negative control. Without device files, the import
  failed on `/dev/urandom`. With only this device readable, all three
  start methods and a checkpoint comparison passed. PyTorch logged a CPU
  information error without `/proc/cpuinfo`. No host shared memory was
  exposed to any workload.
- A fresh build of the working tree on `ddacc7d` ran real GDAC commands
  and daemons in private loopback deployments with virtual hardware.
  Native used its regular Bubblewrap path. The outer fixture provided
  cached dependencies read-only under `/usr/local`. We linked the
  [synthetic training script](integration/testdata/torch_handoff/train.py)
  and checked that preflight left the job count unchanged. Five pairs of
  uninterrupted and paused runs produced identical exported sample
  counts and parameter values (`32 0x1.59195e0000000p+0`). A pause saved
  the first 16 indices. Resume loaded them in fresh scratch space. Each
  successful job released its allocation and finalized exactly once.

Two separate forced stops and two more during overlap passed. In both
overlap trials we enabled sharing and two CPU-only slots, observed six
live training processes, then stopped one job at the checkpoint request
socket. Its three processes exited, its scratch disappeared, its
allocation cleared and the cancelled job exported an empty directory.
The three surviving PIDs stayed unchanged until the pause request.
The survivor resumed on its second attempt and matched the reference.
These checks use the default Python start method of this interpreter.
They do not validate crash recovery or forced stops under the experimental
two-root policy. No rental, production deployment or physical GPU was used.

## Working directory examples across builds

The job file reference now shows how to read a dataset after `cd` and
write to `"$GDAC_OUTPUTS"`. The loopback exercise ran both the relative
path and the absolute variable examples. Both exports contained the
original validation split even after the import source changed. The
script exercise still checks the exact `/job` path on tagged Alpha 4.

- A clean build of `v0.1.0-alpha.4` passed all 29 offline checks and
  seven applicable loopback exercises. The Beta 1 binding exercise skipped.
- The development tree based on `ddacc7d` passed `go test ./cmd/gdac`,
  all 29 offline checks and all eight loopback exercises. The static build
  checked 35 pages, internal links, downloads and the quick reference.
- Both builds used Bubblewrap, temporary deployments, real shell commands
  and virtual GPUs. These results cover documentation compatibility.
  [Rented-host acceptance](docs/design/BETA_1_REVIEW.md#分阶段验收)
  uses a separate experimental build.

## Container RAM after Alpha 4 (T06, T06a, T06b, T38)

- Physical discovery now bounds both total RAM and current headroom by
  the host and each visible hard limit. It resolves the daemon's cgroup
  membership through its mount table. Sampling leaves attributed usage
  in the raw reading for the existing scheduler normalization step.
  The scheduling algorithm, Runtime and virtual hardware remain unchanged.
- In-memory fixtures replayed a reported AutoDL sample with a simulated
  GPU. The host view gave 527992104 KiB total and 250070372 KiB available.
  The v2 limit of 2147483648 B and charge of 511463424 B left 1636020224 B.
  The static check and scheduler both rejected a 9 GiB request. Two 1 GiB
  requests together admitted only one. Tests also covered a tighter
  parent, alternate mount roots, v1 and hybrid membership, an unlimited
  host, missing controllers, invalid readings, concurrent probes,
  charged cache, live and stale measurements, and preemption.
- A temporary Go overlay redirected only the sampler's filesystem root
  to an isolated fixture and used a stub `nvidia-smi`. With race detection,
  the daemon's pre-launch recheck rejected a one-byte deficit, a reduced
  hard limit and a malformed counter, then accepted an exact fit. A separate
  loopback CLI run reported 2 GiB total, 499476 KiB used and `blocked` with
  code `ram` for 9 GiB. Invalid usage produced `resource_unavailable` until
  the next valid sample. The checks created no jobs. No rental host,
  live GDAC network, user workload or physical GPU was accessed.
- The visible hierarchy is the measurement boundary. Hidden ancestors
  and separate per-Runtime limits were not exercised. The original report
  came from a GPU-less container and did not establish a real overdispatch.
- On Go 1.27.5 (Linux amd64), the uncached normal and race suites each
  passed 297 top-level tests in 15 tested packages, including 44 integration
  tests. Only the opt-in NVIDIA probe skipped. The resource package passed
  25 repeated race runs. The failing-driver heartbeat test passed with
  race-instrumented daemons. `go vet ./...`, `gofmt -l` on changed Go files
  and `git diff --cached --check` passed.

## Alpha 4 Linux packages and version reports

GitHub replaced `~` with `.` in the four package filenames on a draft
release. Those names no longer matched `SHA256SUMS`. We rebuilt the same
inputs using `0.1.0-alpha.4` in filenames and `0.1.0~alpha.4` in package
metadata. The four packages were byte-identical to the previous build.
Their filenames matched the installation guide. The site checks and 28
offline examples passed.

We rehearsed `make release` in a disposable tagged checkout on Fedora 45
with Go 1.27.5, dpkg-deb 1.23.11 and RPM 6.1.0. Both Linux architectures
produced a DEB, an RPM and a portable archive. The build extracted each
package and compared both executables byte for byte with the corresponding
archive inputs. All seven files, including the source archive, passed the
outer checksum check. The inner manifests passed on both architectures.

We installed, queried and removed the x86-64 packages with dpkg and DNF
in separate temporary roots and package databases inside a user namespace.
Each installed pair reported the rehearsal tag and commit. The JSON fields
matched. Daemon help and the installed recovery plan worked without creating
a deployment. These checks used Fedora's dpkg tools. We did not run a
Debian or Ubuntu host. The packages were unsigned. DNF accepted the local file under its
default local package policy. Direct RPM installation required a signature
on this host. ARM64 was cross-compiled and inspected only.

The 35-page site, internal links, downloads and skill validation passed.
The extracted x86-64 pair passed 28 offline tests and seven loopback
exercises with virtual GPUs. Alpha 1 and 2 each passed 25 applicable
offline tests and Alpha 3 passed 26. A rebuild of the source archive
passed all 28 offline tests without Git metadata, including the older
JSON revision fallback. No system packages, boot services or active
GDAC deployments were changed.

## Alpha 4 command examples and compatibility

The 35-page site built with valid internal links. The download, page
and skill checks passed. We tested the examples against the extracted
Linux amd64 rehearsal binaries and against clean builds of earlier tags.
Each row counts passing tests. Only exercises for features absent in that
release were skipped.

| Client and daemon | Offline (27) | Loopback (7) |
| --- | ---: | ---: |
| Alpha 1 | 25 | 4 |
| Alpha 2 | 25 | 4 |
| Alpha 3 | 26 | 6 |
| Alpha 4 rehearsal | 27 | 7 |

The new [command example](website/src/content/docs/reference/commands.md#submit-a-script-alpha-4)
uses a fresh deployment. Checking left the queue empty (T14). Submitting
twice with one request ID created one job (T01). Exporting the result
confirmed that the shell saw `/job`. The flag table matched both help
pages, including card selection (T46). Loopback tests ran actual shells
with simulated GPU budgets. They used no physical GPU or existing network.
The extracted amd64 pair also passed `integration/terminal.py` using
a pseudo-terminal and an offline uv environment.

## Alpha 4 archive rehearsal

We ran `make release` with Go 1.27.5 in a disposable Linux checkout
with a local rehearsal tag. The command produced a source archive, a
checksum manifest and static Linux amd64 and arm64 builds of both
programs. We checked the outer and inner checksums, architecture, module
version, revision and clean build state. The target rejected an untagged
revision, a dirty checkout and an existing output directory. It made no
change to the project's tags. ARM64 was cross-compiled only.

## Shell quoting for the proposed submission syntax

We checked the [script example](docs/design/TERMINAL.md#任务参数与脚本提交)
with a stand-in shell function that recorded its arguments. It received
`pwd > outputs/where.txt` as one argument. Only the subsequent `/bin/sh -c`
in a temporary directory created the file. This early check used no GDAC
client, daemon or GPU. See the [Alpha 4 implementation tests](#alpha-4-submission-flags-and-inline-scripts-t01-t14-t46)
for the actual client and daemon.

## Choosing a scheduler

The [README](README.md#scope-and-limitations) and
[Where GDAC fits](website/src/content/docs/index.md#where-gdac-fits)
describe the intended scale of GDAC deployments and the single-host
limit on each job. We checked the link to the
[note on other schedulers](website/src/content/docs/book/what-is-gdac.md#a-note-on-other-schedulers)
and the links to Slurm, Kubernetes, Kueue and Volcano in the generated
site. The local 35-page build, link and download checks and all 26
offline tests passed. We did not run the other schedulers.

We also tested a local Alpha 3 build with only `gdac` and `gdacd` in
the installation directory. The first job and worker enrollment
exercises passed with fresh deployment directories, loopback addresses
and virtual GPUs. The host already had Bubblewrap and the required
kernel features.

## Five parts of the GDAC Book

Before merging the documentation refresh, we checked the staged site in
an isolated copy. The 35-page build, link and download checks, 26 offline
tests, six loopback exercises and the pseudo-terminal test passed. With
Go 1.27.5, the unchanged Go sources at `58d1089` passed `go vet ./...`,
`go test ./...` and `go test -race ./...` in a clean local clone. These
checks used virtual GPU budgets and did not access a live cluster.

The tutorials use `gdac job export` on Alpha 3 and later. On Alpha 1
and 2, the same exercises use `gdac fetch`. With isolated loopback
nodes and virtual GPUs, the first job produced identical files through
both commands on Alpha 3 and the development build. We checked the
JSON receipts and exported the same tokens by job ID and package version.
Both builds passed 26 offline checks and six exercises. Alpha 1 and 2
each passed 25 checks and four exercises, skipping the Alpha 3 cases.
The 35-page site passed link, page and download checks.

Project A now uses `datasets/project-a` throughout the Book. The
[package exercise](website/src/content/docs/book/working-with-packages.mdx)
uses [a one-file example](examples/dataset.toml) to show which validation
split a job read after the source changed. The site built with 35 pages
and passed the link, page and download checks. All 26 offline checks and
six isolated loopback exercises passed with a local development build
and virtual GPU budgets. The transfer used a small fixture.

The [Book](website/src/content/docs/index.md#the-gdac-book) now has
16 chapters and an optional [mathematical appendix](website/src/content/docs/book/the-mathematics-of-preemption.md).
The first job leads into package registration, manual transfer and runtime
setup. The later chapters return to those examples for version selection,
shared environments, publication, access and recovery.

We built the site and checked its internal links, downloads, project
paths and sitemap. A local Chromium run compared the overview with the
sidebar, followed the chapter order and checked all 17 pages at widths
of 375 and 1350 pixels. The appendix loaded all three diagrams and four
MathML expressions. The [return-order check](internal/scheduler/graph_test.go)
passed in an uncached scheduler test run. In the isolated development
checkout, `go test ./...`, `go test -race ./...` and `go vet ./...` passed.

| Clean build | Offline CLI checks | Loopback exercises |
| --- | ---: | ---: |
| Alpha 1 and Alpha 2, each | 25 passed, 1 skipped | 4 passed, 2 skipped |
| Alpha 3 and the development build, each | 26 passed | 6 passed |

The older releases skip the current tldr check and two Alpha 3 workload
exercises. The [two-node test](website/tests/network.mjs) now checks
that a Viewer can see the job, an Operator can read its log and a Worker
with client access set to `none` can receive a copy of a linked dataset.
A second transfer request for that replica completed without a new ID.

We also ran the [chapter 2 job file](website/src/content/docs/book/from-a-command-to-a-job.md)
on Alpha 3 with small Python stand-ins for training and checkpointing.
After a pause and resume, `gdac logs JOB_ID` showed the resumed command,
while the original `main.id` selected the first log. Both submissions
retained their own learning rates in the fetched outputs. These tests
used temporary deployments, real local shell commands and virtual GPU
capacity. We did not train a model, test a live Docker engine or deploy
to separate physical hosts.

## Two submissions from one job file

We checked [From a Command to a Job](website/src/content/docs/book/from-a-command-to-a-job.md)
with a local development build on a private loopback node. A short
`sleep` held the simulated GPU while we submitted the chapter's TOML,
edited the name and learning rate in place, and submitted it again.
Both jobs were queued together. A Python stand-in read the same test
dataset version in both runs and wrote the learning rate to each job's
`outputs/latest.pt`. Fetching the two outputs returned `0.0001` and
`0.001` respectively. This exercised real shell commands with simulated
GPU capacity. We did not train a model or test the checkpoint scripts.

## README quick start

We ran `make build` on `main` (`58d1089`) and `make install` on Alpha 3
(`322c0cc`) with a temporary home directory. Both local clones produced
the expected revision and ran `gdac plan examples/placement.json` offline.

On each build, we started a private loopback node with simulated GPU
capacity and submitted `examples/hello.toml`. The shell command ran on the
CPU. The job succeeded, and both `gdac logs` and the fetched `greeting.txt`
showed `Hello from local`. We stopped both daemons. This check did not
exercise cloning from GitHub or physical GPU discovery.

## Terminal quick reference

The [tldr guide](tldr/README.md) covers the overview and 15 selected
commands. In a temporary custom pages directory, tealdeer 1.9.1 found
all 16 pages by command name. Both option modes rendered all 97 examples.
Repeating the installation left a pre-existing custom page untouched.

The site build checked each download and the archive against the sources.
Two local builds produced byte-identical archives. The 26 offline tests
passed with Alpha 3 (`322c0cc`) and `main` (`963e51d`). The tldr check
queries command help. It does not execute the examples. Six separate Book
exercises passed on loopback with simulated GPUs on `main`.

## Attempt scratch cleanup after Alpha 3 (T89–T89c)

Compute and Worker now reclaim [per-attempt temporary files](docs/design/FILES_AND_ENVIRONMENT.md#临时目录的生命周期)
in the background. Compute checks a committed snapshot before running
the next executor step. Worker asks for up to 64 local attempt IDs in a
poll. A voter only returns matching release records after the transaction
commits. A missing job, a closed session, and administrative abandonment
cannot authorize deletion. Cleanup failures log the original attempt and
retry with backoff from one second to one minute.

The [acceptance cases](docs/design/DESIGN_REVIEW.md#验收计划) ran in
temporary directories on Linux with loopback TLS and virtual GPUs.
Both `go test ./...` and `go test -race ./...` passed 282 top-level
tests each, including 43 integration tests. The live NVIDIA probe was
skipped. `go vet ./...` passed. The four targeted integration tests also
passed with the CLI and daemon built with race detection.

```sh
GDAC_RACE_DAEMONS=1 go test -race -count=1 ./integration -run 'TestScratch|TestNestedPreemption'
```

- **T89** exercised success, failure and cancellation on both roles.
  Hooks could still read scratch, including after a failed interrupt.
  Logs, command records, exported outputs and an in-place publication survived.
- **T89a** covered nested preemption and a pinned Worker instance with
  automatic GC off and 30-day retention. A blocked cleanup did not delay
  resume. After a daemon restart the old directory disappeared and the
  new attempt kept its same-named file and output checkpoint.
- **T89b** took the only voter offline before the main command exited.
  The Worker kept scratch until it could run the authorized finalizer once.
  Unit tests simulated stale reports, lost acknowledgements, forgotten
  attempts and a crash partway through deletion.
- **T89c** exercised directory replacement, links, altered records and
  repeated cleanup. Real Bubblewrap and uv tests covered private and shared
  environments. The Docker test used a simulated CLI and a real temporary
  directory tree. It did not run a container engine.

The node records ownership outside job mounts when creating a new
session. Older directories without this record are left alone. If Linux
cannot report directory identity including birth time, the daemon logs
the issue and preserves the files. No existing deployments were changed.

The operator guide, Book and downloadable GDAC skill distinguish Alpha 3
from the cleanup behavior introduced in `cb92943`. A local site build
produced 30 HTML pages. All 46 distinct root-relative links and asset
paths checked in the HTML resolved under `/gdac/`. The four downloads
matched their sources. These checks covered the local build only.

## Local CI checks before the first push

We tested the [CI commands](#reproduce-validation) in clean local clones
on Linux. `actionlint` 1.7.12 accepted the workflow. The formatting check
rejected an intentionally unformatted file in a temporary repository.

- At `c1fbe04`, we ran the normal suite on Go 1.26.11 and Go 1.27.5,
  and the race suite on Go 1.27.5. Each run passed 273 top-level tests,
  including 40 integration tests. Only the opt-in NVIDIA probe skipped.
- At `cb92943`, Go 1.26.11 passed the build, vet, all tests under
  `cmd/` and `internal/`, and the four scratch and nested preemption
  integration tests.
- Both revisions passed the 30-page site build, link and download
  checks, 25 offline examples, six loopback exercises and the
  pseudo-terminal test with Node.js 26.13.1 and Go 1.27.5.

The tests used virtual GPU budgets and real local processes. In the
[first hosted run](https://github.com/XM-71-HOPE/gdac/actions/runs/52688335583)
at `a6aa0f3`, Docs passed. Go and Race both failed when T77 restarted
daemons before the old directory locks were free.

## GitHub Pages preflight

The [publishing guide](website/README.md#publish-to-github-pages) covers
the release tag and the opt-in deployment from public `main`. In a temporary
clone of `a6aa0f3` with the Pages changes, `actionlint` 1.7.12 accepted
the workflow. A local check exercised the upload and deployment conditions
with different events, refs, repositories, visibility and switch values.

- The build passed on Node.js 26.13.1. Loopback HTTP served 29 pages,
  the 404 page and 20 other paths under `/gdac/`. The four downloads
  matched their sources. The site check rejected a misplaced asset,
  an incorrect canonical URL, a bad sitemap entry and a stray symlink.
- All 25 offline examples, six loopback exercises and the pseudo-terminal
  test passed on Go 1.27.5 with simulated GPU capacity.
- A separate local clone built Alpha 3 at `322c0cc`. The client revision
  matched the tag. The offline recovery plan and 25 Alpha 3 examples passed.

These checks did not upload an artifact or deploy the site. The first
hosted deployment still needs verification.

## Security reporting before public release

We checked the [security policy](SECURITY.md) against the node roles,
client access checks and Worker publication rules. The documentation
site built 30 pages and passed its internal link and download checks.
This was a documentation review. No vulnerability report was submitted.

The repository was private at review time. When it goes public,
[enable private vulnerability reporting](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/configure-vulnerability-reporting/configure-for-a-repository)
and confirm that a signed-in user without repository privileges can see
**Report a vulnerability** on the Advisories page. Check this before
announcing the release. Adding `SECURITY.md` alone doesn't enable the form.

## Alpha 3 release checks

The initial candidate at `afdcda1` included the H and L dashboard
shortcuts. The final local tag also includes the Alpha 3 documentation
and compatibility checks. To identify the tagged commit, run
`git rev-parse --verify 'refs/tags/v0.1.0-alpha.3^{commit}'`.

We built the initial candidate in two clean local clones on Linux amd64
with Go 1.27.5. Both copies of each program matched byte for byte.
The earlier build from the same commit before tagging had a different
module version. Check both programs with `go version -m bin/gdac bin/gdacd`
when assembling release archives. The CLI alone reports the revision.

The [installation guide](website/src/content/docs/installation.md#check-the-revision)
explains how to identify each release. The [documentation tests](website/README.md#test-the-exercises)
rejected Alpha 2 under the Alpha 3 profile and Alpha 1 under the Alpha 2
profile. The updated site built 30 pages, passed internal link and
download checks, and the standalone skill passed its format check.

We rehearsed moving the local tag in an isolated clone. The Alpha 3
profile accepted the new build and rejected the earlier `afdcda1`
client even though both expose the same commands. The revised guide
and tests passed the site build, 25 offline tests and six loopback
exercises with virtual GPU capacity. The repository checks also passed
with `go test ./...`, `go test -race ./...` and `go vet ./...`. Go
reused cached results for some packages. The race run executed the
integration suite again.

| Local tag | Offline documentation tests | Loopback exercises |
| --- | --- | --- |
| `v0.1.0-alpha.1` | 25 passed | 4 passed, 2 unsupported |
| `v0.1.0-alpha.2` | 25 passed | 4 passed, 2 unsupported |
| `v0.1.0-alpha.3` | 25 passed | 6 passed |

The Alpha 3 build also passed the terminal smoke test and the offline
recovery plan from the installation guide. These checks used temporary
directories, loopback and virtual GPU capacity. No live network or
physical GPU participated in this release check.

## Documentation and skill compatibility before Alpha 3 (T80–T88)

For the initial compatibility pass, we built both programs from
Alpha 1, Alpha 2 and the working tree. Each
passed 25 offline tests, including command tables, job parsing, skill
examples and the differences in CPU-only, Python and version syntax.
The site built 30 pages with valid internal links. The skill, host policy,
tldr page and license downloads matched their sources. The standalone
skill passed its format check. An independent agent drafted a CPU-only
producer with a read-only Python 3.12 venv and validated it locally on
development. It identified the incompatible Alpha 2 parser without a
network connection. This doesn't test automatic discovery in every agent.

On isolated loopback networks each alpha passed four common exercises.
The two development-only tests skipped on both alphas. Development
passed all six. The new [workload tests](website/tests/workloads.mjs)
hold the CPU-only limit at zero to observe a reservation, replay one
request ID, then allow the producer to run. They check publication,
consumer output, both exports, root registration, a rejected import,
unchanged link usage and release versus prerelease selection. Shell
commands ran with virtual GPU capacity. Fixtures were tiny local files.

A separate private upgrade rehearsal started the previously installed
client and daemon on loopback, ran the greeting job, stopped the daemon
and used the development pair with the same directory. Querying roots
too early returned an unconfirmed-node error. Waiting for an online,
ready report after restart preserved the membership, the one original
attempt and its exported greeting. Storage, root inspection and a
CPU-only preflight succeeded. No live project files entered this test.

### Live single-node upgrade

We stopped an idle single-Compute network after checking that its queue
and catalog were empty. We backed up the previous programs and stopped
node state privately, then installed the tested pair. A fresh build
matched both binaries. The running daemon matched the installed file.
The membership report was unchanged after restart. On the existing
physical workstation, the node reported online and ready. Querying
package roots and storage and checking the CPU and GPU job examples
succeeded. Those checks alone launched no workload. We left the storage
limit at its default. No other network or host was upgraded.

### Four projects on one physical GPU (development)

After checking the installed programs and the documentation, we submitted
nine jobs to the same node with an RTX 5060 Ti. Seven succeeded, including
two corrected submissions. The two original failures remain in the job
history. All ten attempts, including one resume, reported release. Both
test API listeners closed. No other host, transfer or fleet failover was
involved.

| Workload | Observed result | Boundary |
| --- | --- | --- |
| CPU preprocessing and tiny training | A pause after batch three resumed at batch four. The final checkpoint matched an uninterrupted run byte for byte. Both jobs used the same read-only venv file inode. Three training steps used CUDA attention with a CPU reference. | Synthetic input, 896 parameters. The real corpus, full PyTorch environment and long training runs remain untested. |
| Vision | CPU decoding reproduced all 113,400 reference values. A separate ONNX inference ran. A headless Unity player returned four valid 640 × 320 views through OpenGL 4.5 without desktop credentials. | One camera setup and one inference sample. No claim about other graphics backends. |
| Image service | The first code package omitted a Python module. A corrected package ran a CUDA VAE encode and decode through the loopback API and exported a 128 × 96 PNG. | No diffusion sampling or custom nodes. |
| Text service | The first launch could not find a model profile. Passing the package path explicitly produced a successful chat completion on loopback. | One short request with a 4K context setting. No load test. |

All 15 local replicas were healthy links. The 27 input bindings
across the ten attempts matched their registered version digests.
Their package manifests covered 45,039,449,895 bytes in total. The storage report showed zero managed package
and staging bytes. It still counted about 215 MiB in the work tree,
mostly session scratch files from the two services. The inbox and
external files are outside this measure. The limit tests used
isolated fixtures. We left the live limit unset.

The two corrected jobs illustrate the boundary of `check --details`.
A match cannot establish that the requested interpreter exists or that
an application can find all its modules and profiles. Both failures
were resolved in the project inputs or command. No runtime workaround
was needed.

## Package version parser before wildcard support (T87 baseline)

An offline check copied variants of `examples/books.toml` with the local
`gdac template copy` command in fresh temporary directories. The CLI
accepted `1.1.0` and `>=1.0.0, <2.0.0`. It rejected `1.1.0-alpha.2`,
`1.*.0-alpha.*`, `1.1.0-alpha.x` and `1.x.0` as invalid version
constraints. This was the baseline before the [development matching rules](docs/design/FILES_AND_ENVIRONMENT.md#预发布版本和通配符). No network or job execution was involved.

## Waiting for an interrupt (T86 baseline)

We simulated eight minutes of checkpointing in the control state
machine on Alpha 2 and the development tree before the
[independent dispatch change](docs/design/SCHEDULER.md#交接期间的独立派发).
The node allowed concurrency and had a 16 GiB card and a 4 GiB card.
While training held the large card, a manual pause allowed a new job
onto the small card. Automatic preemption kept that job waiting with
`handoff in progress` until release. This reproduces the limitation
that T86 addresses.

In both cases the interrupt was still running after eight simulated
minutes. After it succeeded, the job showed `running` until the main
command exited. The attempt still needed separate release verification.
We used a temporary Go test overlay, a simulated clock and synthetic
executor reports. No trainer or physical GPU was involved.

We also checked 12 offline `gdac plan` snapshots per build for T86a.
On a 64 GiB host, we swapped the 24 and 48 GiB RAM requests of training
and image generation, then tried a 16 or 32 GiB inference job during
training, after the handoff and after recovery. The waiting graph
preserved the larger commitment. These snapshots test capacity in
each state separately. They do not exercise dispatch during a live
handoff or the failover cases in T86b.

The 29-page documentation build, internal links and download checks
passed. All 23 offline documentation tests passed with each of the
Alpha 1, Alpha 2 and development CLI builds.

## Package Roots walkthrough (T84–T84b)

We tested the [operator commands](OPERATIONS.md#check-a-target-node) on
a development build with temporary node directories, loopback connections,
virtual GPUs and small sample files. The local text report listed the
inbox. JSON queries through a voter returned the target Entry's and
Worker's own directories. Viewer queries failed without disclosing the
paths. Offline targets returned an error. After removing all roots on
the local node, a restart preserved the successful empty result.

With both a parent and child root, removing the parent reported only
the one link that would lose access. Forced removal blocked export of
that link and left the source intact. The child link and an imported
copy still exported the expected bytes. Reauthorizing and verifying
restored the first export.

A separate single-node run initialized Alpha 2, registered an external
directory, stopped the daemon and started the development build on the
same state. The inbox and the legacy root appeared in the JSON report.
The old package passed verification and exported the original bytes.
Attempts to approve a symlink, the deployment's parent and a private
node directory failed. This tested a stopped, single-node upgrade with
one linked package. Mixed versions are unsupported.

The [command reference](website/src/content/docs/reference/commands.md#added-in-alpha-3)
separates commands added in Alpha 3 from those in Alpha 1 and Alpha 2.
The 29-page build, internal link validation and download comparisons
passed. All 23 offline documentation tests passed separately against
builds from Alpha 1, Alpha 2 and the development tree with Package Roots.
The comparison includes nested job actions and checks the three roots
verbs against the development CLI's help.

## Approved dataset directories before the roots CLI

The [registration walkthrough](OPERATIONS.md#register-a-dataset-where-it-already-lives)
was checked with a temporary loopback node, a virtual GPU and a one-file
dataset. The development CLI rejected the external directory by default.
After a restart with that exact directory in `link_roots`, `package link`
and `package verify` succeeded. A sibling with a similar name remained
outside the allowed roots. The path was absent from `--json node inspect`.
After removing the root and restarting, `package export` failed with
`invalid replica path` and the original file was intact.

## Preprocessing and job outputs (T80–T83)

The [workload design](docs/design/WORKLOADS.md) and
[operator walkthrough](OPERATIONS.md#from-preprocessing-to-training)
describe the development build. These features are outside Alpha 1 and 2.

- **T80.** Domain and editor tests cover omission of the GPU table,
  explicit empty requests, zero count and exclusivity. Scheduler tests
  cover CPU slots in the waiting graph, RAM, strict queues, preemption
  and recovery. A disabled node neither prepares nor starts auto-transfer
  for a CPU-only request.
- **T81.** A six-job simulation checks the candidate set on one and two
  cards, an occupied spare, zero lookahead and missing prerequisites.
  A separate loopback run queued six jobs requesting one whole virtual
  GPU each. An imported environment package selected system Python 3.15.
  While the first job ran, twelve consecutive samples showed two
  prepared instances including the running job. After all six finished,
  each had a separate output directory and instance reference. All six
  reported the same Python prefix and linked to the same ready marker.
  That run used an empty venv.

  A second loopback run installed a local wheel with an 8 MiB test file.
  Twelve jobs imported the module and checked the file size. The six
  writable jobs had six separate installed copies (48 MiB). The six
  read-only jobs shared one (8 MiB). Counts are by inode under the
  reported Python prefixes on tmpfs. These are logical bytes for one
  installed file, excluding the source wheel, uv cache and other venv
  files. Physical disk use with PyTorch remains unmeasured.

  In a concurrent runtime test, Bubblewrap denied a write to the shared
  venv and the second job ran after the first reference was removed.
  The default writable venv still persists across attempts.
- **T82.** Synthetic timestamps exercise the full seven-day boundary.
  A separate temporary deployment used six daemon starts to check
  disabled collection, first eligibility, persistence across restart,
  pinning and expiry with retention shortened to one second. After
  collection, job and package exports returned the same original data.
  Compute and Worker tests cover manual collection and pinning.
- **T83.** Two concurrent submissions competed for one package version.
  Only one succeeded. The other left its second target free. A Worker
  with no client write access published one directory and failed on a
  missing sibling. A waiting job on Compute obtained the first package
  by auto-transfer and printed the expected contents. Retry, abandonment,
  manual publication, selective export, verification and unlink were
  exercised. An Entry received a copy and served a verified export.
  Control and daemon tests reject wrong producers, paths, attempts,
  operations, invalid manifests and stale results after a new reservation.
  The two [example jobs](OPERATIONS.md#from-preprocessing-to-training)
  passed in submission order with the consumer first. Its initial check
  exited 1. After publication its log contained `3` and an export matched
  the source bytes. The test waits for the first resource sample because
  checking earlier can return an inconclusive result with exit code 2.

`go test ./...`, `go test -race ./...` and `go vet ./...` passed.
A static build in a temporary directory also passed the offline
`integration/terminal.py` checks with a real pseudo-terminal. A focused
race run instrumented the daemons for all four workload integration tests,
including the example jobs.

The integration tests use loopback TLS, isolated directories, real shell
commands and virtual GPU budgets. They require Linux namespaces and
Bubblewrap. The venv checks use uv offline. No real training, GPU, Docker
engine, WAN transfer or large model installation was tested in this pass.

```sh
UV_OFFLINE=1 UV_PYTHON_DOWNLOADS=never go test -count=1 -run 'T8[0-3]' ./...
GDAC_RACE_DAEMONS=1 UV_OFFLINE=1 UV_PYTHON_DOWNLOADS=never go test -race -count=1 -run 'T8[0-3]' ./integration
```

## Waiting for a package before its first import (T14, T83 baseline)

A temporary integration test ran the CLI and daemon from
`v0.1.0-alpha.1`, `v0.1.0-alpha.2` and the working tree with the T80
changes. Each run used a fresh one-node loopback network, a virtual GPU
and a shell command that read a test file.

- With no `datasets/tokens@1.0.0`, `check --details` exited 1 and reported
  `missing_local`. Adding `--auto-transfer` gave `no_source` and exit 1.
  A malformed package name and the proposed `[publish]` table each
  produced exit 2 on check. Submission rejected both as `invalid_spec`.
- A valid request for the absent version entered the queue with zero
  attempts. Importing only `1.1.0` left it waiting. After importing
  `1.0.0`, a fresh check under a separate job name exited 0. The
  original job read the expected bytes and succeeded without resubmission.

This baseline covered late registration by import. The development build
now reports reserved producers and supports publication as described above.

## Entry package storage

`v0.1.0-alpha.2` (`1e646e3`) adds [package storage on an Entry](OPERATIONS.md#manage-packages-on-a-worker-or-entry).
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
- A loopback upgrade from the Alpha 1 pilot kept the node directories and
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

### T77 shutdown and restart

Both Go jobs in Actions run `52688335583` at `a6aa0f3` reported three
directory lock conflicts before the second round timed out waiting for
`127.0.0.12`. The test waited for Bubblewrap to exit while the daemon
inside its PID namespace still held `daemon.lock`. T77 now checks that
each exclusive lock can be acquired and released before reusing the
directories. The daemon still rejects a second owner immediately.

Local probes found the lock busy immediately after all 12 wrapper exits
across two runs, one each with Bubblewrap 0.13.1 and Ubuntu's
`0.11.1-1ubuntu0.3`. A temporary Go test overlay delayed shutdown by
500 ms. It reproduced all three conflicts and the missing listener before
the fix and passed afterward.

With the Ubuntu binary, T77 passed three consecutive runs on two CPUs
in each CI configuration (Go 1.26.12 and Go 1.27.5 with `-race`).
Both full suites passed 282 top-level tests each, including 43 integration
tests. Only the opt-in NVIDIA probe skipped. Both versions passed
`go vet ./...`. T76 and T77 also passed with Bubblewrap 0.13.1 and
`GDAC_RACE_DAEMONS=1` on Go 1.27.5 with `-race`. These were isolated
local tests.

In Actions run `52784569133` at `df24f2b`, both Go jobs still found the
first voter's lock busy five seconds after Bubblewrap exited. A local
test overlay removed `--die-with-parent` to simulate a daemon surviving
its wrapper. It reproduced the timeout. T77 now starts each wrapper in
its own process group. The test rig stops the whole group and reaps the
wrapper. T77 still checks the lock before restarting the voters.

The same overlay passed after this change. On Go 1.27.5 the unmodified
T77 test also passed twice per mode (ordinary and race) with each of
Bubblewrap 0.13.1 and 0.11.1. The 0.13.1 race runs used
`GDAC_RACE_DAEMONS=1`. The full `go test ./...` and `go test -race ./...`
suites passed with caching disabled, as did `go vet ./...`. These tests
used loopback, temporary node directories and virtual GPUs. No live
cluster was involved.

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

In a separate single-host deployment, the installed CLI and daemon used
the default deployment root and a private network address. `gdac nodes`
reported one ready compute node. `gdac node inspect` matched the physical
RTX 5060 Ti and its 16,311 MiB of VRAM to the driver report.
`gdac check examples/hello.toml --details` found a hardware match and
flagged the files and native environment as unverified (T14). The job
history stayed empty. This check covered neither GPU execution nor
connectivity from another host.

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

The [CI workflow](.github/workflows/ci.yml) runs the regular Go tests on
Go 1.26 and the race detector on Go 1.27. Start in the repository root
on Linux. Both `gofmt -l` and `git diff` should produce no output.

```sh
uv --version
/usr/bin/python3 --version
bwrap --unshare-user --unshare-pid --ro-bind / / --proc /proc /bin/true
git ls-files -z -- '*.go' | xargs -0 -r gofmt -l
go mod download
go mod verify
go vet ./...
make build
git diff --exit-code -- go.mod go.sum
UV_OFFLINE=1 go test -count=1 -timeout=25m ./...
UV_OFFLINE=1 go test -race -count=1 -timeout=25m ./...
```

For a quick local pass, use `go test -short ./...`. Missing external
prerequisites can skip individual tests. Use `-v` to see skips.
`GDAC_RACE_DAEMONS=1 go test -race -count=1 ./integration`
also instruments the subprocess binaries built by the harness. Integration
tests use temporary deployments and real processes. The regular suite uses
virtual GPU budgets. `GDAC_TEST_NVIDIA=1` enables the additional hardware probe.

For the Docs check, use Node.js 26 and Go 1.27. The
[documentation guide](website/README.md#test-the-exercises) lists the
loopback ports and explains how to run one exercise at a time.

```sh
(
  set -e
  export UV_OFFLINE=1 ASTRO_TELEMETRY_DISABLED=1
  cd website
  npm ci --no-audit --no-fund
  npm run check
  npm run test:loopback
  cd ..
  /usr/bin/python3 integration/terminal.py
)
```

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

`TestInspectorFields`, `TestInspectorLongDescription` and
`TestInspectorNodeRefresh` cover the dashboard parts of T70 and T72.
They check Viewer navigation, open and closed jobs, empty descriptions,
line and page movement, JSON, menu focus and GPU reordering. Simulated
frames include 24×12 and 38-column terminals, with CJK text, emoji, blank
lines, control characters and color disabled. The 38×32 PTY scenario in
`integration/terminal.py` expands a queued job's VRAM reason and then
expands and folds its description on an isolated loopback node with a
virtual GPU. The focused Go tests, full Go and race suites, `go vet ./...`
and the PTY script passed. No live cluster or physical GPU was used.

`TestInspectorAutoTransfer` checks the job's opt-in and the node's acceptance
of automatic transfers. Both inspectors label the setting `Auto-transfer` and
align its value with neighboring fields. A separate PTY check on an isolated
loopback node with a virtual GPU showed `no` for the queued job and `yes` for
the node at 24, 27, 28, 38, 80 and 120 columns. Only the two narrowest
layouts shortened the label. No package transfer was requested.

`TestDashboardTabShortcuts` cycles through all four tabs in both directions,
checks that Jobs keeps its selection and types uppercase H and L in the
command bar. `TestInspectorNavigation` checks the search field. The PTY test
uses the same shortcuts to cross the Jobs and Templates boundary in both
directions on an isolated loopback network with a virtual GPU.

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

The [English site](website/README.md) initially covered `v0.1.0-alpha.1`
(`c5ff3fe`) and `v0.1.0-alpha.2` (`1e646e3`). The first local pilot
tag was renamed from `v0.1.0` to `v0.1.0-alpha.1` at the same commit.
The original Linux amd64 archive retains its filename and contents.
Its checksum and extracted manifest passed. The [README](README.md),
[operator guide](OPERATIONS.md), [license](LICENSE) and site were
integrated after both snapshots.

After the [Entry storage change](#entry-package-storage), the Book,
command reference and operator guide identify the newer build where
required. The 22 offline documentation tests passed again with both
original pilot builds. The site build, link and download checks and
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

## Dashboard in the first job tutorial

The installed client and daemon were exercised on a temporary loopback
network with one simulated 16 GiB GPU. After the real shell job finished,
a 120-column pseudo-terminal opened `gdac tui`. Pressing `a` showed
`hello`, and `l` showed the full ID from the receipt. Esc returned to
Jobs and `q` restored the terminal. The client could still fetch the
greeting. A separate `gdac tui --overview` session showed the simulated
device and restored the terminal on exit.

## Agent instructions and job submission

The [standalone skill](skills/gdac/SKILL.md) and [host instructions](skills/host-policy.md)
are separate downloads. The site build, internal link check, download
comparison, skill frontmatter check and 23 offline documentation tests
passed. The job file test parses the skill's TOML through the CLI.

Both Bash copy examples in the [agent setup guide](website/src/content/docs/guides/install-agent-skill.mdx)
were checked with a temporary home directory containing a space in its
path. Both rejected an unrelated skill, copied the downloaded file
unchanged and preserved local edits on a second run. Neither example
wrote to an agent's persistent instructions.

A separate trial used the installed CLI, a temporary loopback network
and a simulated 16 GiB GPU. With both inputs missing, the submission
example stopped at preflight and left the queue empty (T14). After
importing two small fixtures, the same example ran a Python script in
a private uv environment. Replaying the saved request after closure
returned the same job ID and left one job in history (T01). The fetched
file matched the input. This exercised the shell and Python workflow.
Automatic skill selection across agent tools and GPU training remain
untested in this trial.

## Pre-publication history check

After updating Git identity metadata, all 49 commits retained their
original trees, messages, author and committer names, dates and parent
order. Both annotated tags still select the same source trees. The four
branch tips and both tags passed a restore check. A fresh mirror contained
no occurrences of the previous email address in its Git objects.

Existing binaries keep the revision embedded at build time. The
[installation table](website/src/content/docs/installation.md#check-the-revision)
maps the two pilot builds to their tags. The local build reporting
`c7a20eb` used the same tree as `2bc550f`.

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

## Backend regression checks for Package Roots (T84–T84b)

In a disposable loopback network with virtual GPU budgets, the CLI queried
the actual inbox and edited roots on a Compute, Worker, Entry and Voter.
The Entry client was denied at none and Viewer access and succeeded as
Operator. Overlapping roots, forced withdrawal, preservation of a managed
import, explicit empty roots, a stopped Worker and verification after
reauthorization were exercised. Unit tests cover legacy roots, malformed
ACLs, directory boundaries and invalidation of both pending and completed
remote receipts. Local edits use a node directory lock. Withdrawal needs
a voter transaction before the local ACL replacement. If persistence or
the response fails, check both the local roots and replica status before
retrying. Open descriptors and existing mounts are not recalled.

## Backend regression checks for workloads (T80–T83 and T85)

- Scheduler and control tests covered two CPU slots under strict queuing,
  vendor-incompatible preparation candidates, old exclusive-flag submission
  receipts, and exact input and environment self-dependencies.
- A read-only venv build publishes a private reference atomically. Startup
  recovery was tested with a held builder lock, staging references,
  unreferenced builds and retained references. Real local uv and Bubblewrap
  passed the private and concurrent read-only environment tests.
- An isolated Worker returned 2,700 simulated unused instance deletions and
  preserved one pinned instance. Eligibility is refreshed in batches of 64.
  Remote receipts use pages of at most 192 rows. A unit test disabled
  automatic GC after the first batch and checked that cleanup stopped.
- The job export test read a nested directory even with an invalid symlink
  outside that directory. Full export and export through the link failed.
- T85 used byte counts at 128 MiB minus one, exactly 128 MiB and one byte
  above, plus a small JSON manifest with escaped characters and a scaled
  cutoff. No 128 MiB payload was materialized. Registration, publication
  and transfer admission use the same canonical JSON check. Verification
  of existing records retains the original digest rules.

The focused instrumented daemon run passed Package Roots, Worker GC,
subtree export, Worker publication and read-only retention. These tests
used temporary roots and loopback only, with no live cluster or GPU.

## Independent dispatch during interruption (T86, T86a, T86b)

The control plane keeps the proposed allocation graph with each pending
handoff. Scheduling checks the live and projected graphs on the same GPUs
and charges each independent assignment to both. The projection is only a
capacity constraint. Actual commands still need separate grants. The leader
replans from current evidence after the stops settle. An older handoff
without a persisted target waits conservatively. This change does not
start a second preemption or relax automatic transfer eligibility.

- A simulated eight-minute checkpoint covered manual pause and automatic
  preemption, with small-card work arriving either in the original round
  or during the wait. The CLI and TUI tests distinguished the interrupt
  script, main exit and resource verification. No reliable start time for
  each phase is stored, so the UI omits elapsed time.
- With 64 GiB of RAM and 24/48 GiB demands in both orders, 16 GiB fit and
  32 GiB waited. Tests cover cumulative admissions, measured and external
  use, a receiver adding a GPU, strict ordering, exclusivity, CPU-only
  slots, first-start conditions on another node and nested recovery.
  A temporary independent check compared 3,888 combinations of a
  three-job wait chain and three new requests with direct capacity sums.
- Serializing and reloading the control state simulated leader replacement
  with partially completed stops and an unknown outcome. Tests kept the
  original command IDs, recovered after cancellation and retained independent
  work. Other cases cover a failed stop, a failed environment recheck and
  missing or incomplete projections.
- A separate loopback test ran shell workloads on two virtual cards and
  restarted the actual daemon while the interrupt script waited on a file.
  Checking only final outcomes initially missed training resuming too soon
  after restart. The receiver is now included in preparation rechecks even
  at zero lookahead. The test observes the receiver running alongside the
  independent job while training is still suspended, then verifies one
  resume. It passed twice with race-instrumented child programs, alongside
  the existing preemption and nested recovery tests. No physical GPU or
  production node was used.

## Combined backend verification for T80–T86b

Full uncached `go test ./...` and `go test -race ./...` passed. The final
race log recorded 257 passing top-level tests across 13 packages, including
37 integration tests. Only the opt-in physical NVIDIA probe was skipped.
The scheduler, control and CLI T86 cases also passed 20 repeated race runs.
The full runs instrument Go tests. The separate targeted runs above set
`GDAC_RACE_DAEMONS=1` to instrument the child executables too.

A temporary filesystem quota and interrupted parallel test processes
required isolated retries. The final race run completed on its own in
a fresh directory under `/var/tmp`. `go vet ./...`, `git diff --check`
and `git diff --cached --check` passed. Nothing was staged or deployed.

## Backend verification for package selectors and managed storage (T87–T88a)

- **T87 and T87a.** The CLI, local template reader, TUI inspector, preflight,
  placement and publication tests cover exact prereleases and whole-field
  patterns for data and environment inputs. An isolated CLI test registered
  `1.2.0`, `1.3.0-alpha.2` and `1.3.0-alpha.10`. The stable pattern and
  ordinary range selected `1.2.0`. A template with `1.*.0-alpha.*` ran with
  `alpha.10`. After Pause, registering `alpha.11` and resuming preserved
  both input digests and produced the original sample. Exact manual and
  automatic publications passed. Registration and publication rejected
  wildcard targets. Separate state tests reloaded the locks and refused
  a replacement for a missing pinned input. Build metadata is unsupported.
- **T88 and T88a.** Tiny files and synthetic byte counts tested the
  190/200 GiB boundary, filesystem headroom, duplicate content, hard links,
  shared bases, partial receives, concurrent writers and invalid reports.
  On-demand scans count logical bytes in managed package and runtime trees.
  A limited import or receive checks its net growth under the store lock.
  There is no scan in the scheduling loop. Outputs, environments and caches
  can still grow over budget.
- Loopback tests used temporary directories, virtual GPU capacity, native
  commands and real CLI and daemon processes. They covered all four roles,
  Operator and Admin access, Viewer and unprivileged denial, policy replay,
  conflicting request IDs, Worker restart, offline handling, and restoring
  unlimited storage. A Worker rejected manual and automatic transfers.
  Both failures appeared in the package inspection JSON. Raising the limit
  and retrying the job allowed the transfer to finish. The output then
  exceeded the limit and was published in place without double counting.
- The focused unit cases passed five race runs. All three new integration
  cases passed with child processes instrumented using
  `GDAC_RACE_DAEMONS=1 go test -race -count=1 ./integration -run 'StorageLimit|Prerelease'`.
  No physical GPU, production service or project data was used.
- Full uncached normal and race runs each passed 272 top-level tests
  across 13 tested packages, including 40 integration cases. Only the
  opt-in physical NVIDIA probe skipped. One intermediate race run exposed
  a test fixture that assumed election implied an available resource
  sample. T87a now waits for readiness before checking selectors. It
  passed five consecutive instrumented repetitions and the full race
  rerun. Production readiness rules were unchanged.
- `go vet ./...`, `git diff --check` and `git diff --cached --check` passed.
  This backend pass did not stage, commit, deploy or contact project users.

## Alpha 4 submission flags and inline scripts (T01, T14, T46)

The CLI and TUI now implement the submission syntax from the earlier
[shell quoting check](#shell-quoting-for-the-proposed-submission-syntax).
`submit` and `check` accept one file, one local template or one non-blank
script argument after `--`. Resource flags fill in or replace fields before
strict job validation. Host RAM remains required. Omitting GPU options
creates a CPU-only job. No Runtime permissions or mounts changed.

- **T01.** The client derives the automatic `script-` name from the request
  ID. A retry returned the same job and name with one execution. Reusing
  the ID with different command text returned `request_id_conflict`.
  The inline submission receipt redacts `commands.start` in JSON. The full
  text remains in the job for execution and authorized inspection. The
  command bar omits inline scripts from history and from running and result
  headings. Explicit editing retains the original text.
- **T14.** A CLI dry run left no marker, job or publication reservation.
  Invalid and multi-argument scripts returned exit code 2 from `check`.
  A native submission preserved spaces, newlines, quotes and redirection.
  Its command ran in `/job` without a variable set only on the client.
- **T46.** Tests replaced count with cards and cards with a positive count
  or `all`, preserved other requirements and the original template bytes,
  rejected competing selectors and duplicate cards, and checked repeated
  label groups, preferences, dependencies and publication validation.
  A one-card virtual node accepted a named card override and rejected the
  original two-card request.
  An additional CLI smoke test ran four jobs on a virtual node with
  16 GiB and 12 GiB cards. Named and all-card requests used both devices.
  A preference selected the second card, and the unmodified template still
  selected the first. Requiring 13 GiB on all cards failed preflight.
- `GDAC_RACE_DAEMONS=1 go test -race -count=3 ./integration -run '^TestScriptSubmissionT01T14T46$'`
  passed with instrumented clients and daemons. The existing
  `integration/terminal.py` smoke test passed. A separate temporary PTY
  exercise submitted a quoted command through the TUI and replayed it
  from the CLI. A fresh request ID produced a second job. Both wrote the
  expected working directory, and the terminal settings were restored.
- Tests used isolated temporary deployments, loopback, virtual GPU budgets
  and offline uv. No production cluster, project data or physical GPU was
  used. The local toolchain was Go 1.27.5 on Linux amd64.
- Full uncached `go test ./...` and `go test -race ./...` each passed 288
  top-level tests across 13 tested packages, including 44 integration
  cases. Only the opt-in physical NVIDIA probe was skipped. `go vet ./...`,
  `gofmt -l` on the changed Go files and `git diff --cached --check` passed.

## Alpha 4 local version reporting and daemon help

- `gdac` and `gdacd` share the same embedded build information. Text output
  contains the program name, the Go module version and the full revision.
  It retains Go's pseudo-version for development builds, including any
  `+dirty` suffix, and appends `+modified` to a modified revision.
  `--json --version` returns `version` and `revision` as strings and
  `modified` as a boolean. With no version or VCS stamps, the text ends in
  `devel unknown` and both JSON strings fall back to `devel`.
- Unit tests covered synthetic tagged, modified and missing metadata.
  Executables built with `-trimpath` and both settings of `-buildvcs` matched
  `go version -m`. A separate smoke test put a FIFO with no writer at
  `GDAC_ROOT/local.json`. Help and version queries exited successfully
  without waiting on the selector or writing node files. The daemon sent
  help to stdout for both `-h` and `--help` and rejected invalid argument
  combinations with exit code 2 and diagnostics on stderr.
- The daemon still checks Runtime helpers first. Foreground selection tests
  covered explicit directories, `GDAC_NODE_DIR` and the default local node.
  The full integration suite used isolated loopback deployments and virtual
  GPUs, including the manual start and stop test and real shell jobs.
  No tag, release package, live node or physical GPU was used.
- On Go 1.27.5 (Linux amd64), the uncached normal and race runs each
  passed 292 top-level tests in 15 tested packages, including 44 integration
  cases. Only the opt-in physical NVIDIA probe skipped. `go vet ./...`,
  `gofmt -l` on the changed files and `git diff --cached --check` passed.

## First-start GPU placement (T90, T90a, T90b)

- Added `requires.gpu.same_as` and `--gpu-same-as JOB|self` to the
  shared submit/check path. A reference binds to a stable ID on submission.
  The first start command with confirmed running or exit evidence supplies
  the node and full UUID set. The control plane derives it from existing
  durable attempts. Scheduler snapshots carry the resolved set separately
  from the job's own hard constraints.
- Tests cover unstarted and sealed attempts, a direct exit report,
  reassignment, state reload, cancellation before launch, reference
  disambiguation, rename and request replay. They also check idle placement,
  missing or replaced devices, snapshot round trips, strict set matching,
  preemption, preparation order, automatic transfer eligibility and Worker
  redaction. An unconstrained job can still resume on another GPU.
- `TestSameAsT90` uses an isolated loopback cluster, real shell commands,
  two virtual GPUs and an enrolled Worker. It checks advance submission,
  a read-only pending preflight, a success dependency, pause and release,
  a busy original card, multi-GPU overlap and following a closed Worker
  job by ID. The scenario also passed with `GDAC_RACE_DAEMONS=1` and
  `go test -race`. Focused unit tests passed 25 times under the race detector.
- A separate temporary Go overlay ran three voting daemons, each with
  identical pairs of virtual UUIDs, under race detection. After a higher
  priority follower preempted the first job, the test stopped the leader.
  The remaining majority elected a replacement. The job resumed once and
  its success-dependent follower ran once on the original node and GPU.
  This additional exercise used disposable test processes only.
- Go 1.27.5 (Linux amd64). The uncached normal and race suites each passed
  301 top-level tests across 15 tested packages, including 45 integration
  tests. Only the opt-in physical NVIDIA probe skipped. `go vet ./...`,
  `gofmt -l` on all changed Go files and `git diff --cached --check` passed.
  No live GDAC deployment, user jobs or physical GPUs were used.

## Unix identity and Landlock test builds

This branch starts at `ddacc7d`. The default build keeps the existing
Bubblewrap and Docker execution paths. No Job field or network control
selects the new implementation. **Do not use either lab build on a real
cluster.** The following results exercise the official Native and venv
code, the ordinary control plane and disposable Worker directories.

### CPU verification on loopback

The local test ran inside a diskless QEMU guest with Linux
`7.3.9-300.fc45.x86_64`, Landlock ABI 11, a fresh tmpfs, loopback only,
no shared host paths and no GPU. The guest controller ran as root. Each
Job used an independent numeric UID/GID and the input read group. No
host accounts, permissions, running nodes or existing jobs were changed.

- `TestUnixWorkerLab` used CLI check, one real submit, a voting node and
  a Worker with a virtual budget. It verified that check created no Job,
  the command started once, the UID/GID was 45101, a controller environment
  sentinel was absent, and the child could use absolute GDAC paths after
  changing directory. The linked input and its permissions survived. The
  command could not read an undeclared sibling or write the input. Foreground
  finalize, release, allocation removal and exported bytes were verified.
- With `GDAC_UNIX_EXTENDED=1` the same test passed in 47.67 s on the
  candidate tree. A second guest run with a race-instrumented gdacd passed
  in 102.19 s after adding its missing resolver library to the temporary
  guest image. Two Jobs used different identities and the same read-only
  Python base. A private writable venv retained a file for finalize.
  The builds used local uv and a system interpreter with no dependencies
  to download. Build commands were restricted before invocation, with an
  offline private uv cache and no writable shared cache.
- The extended fixture also exercised managed import, Worker death and
  restart with a live command, a real interrupt signal check, pause and
  resume in a fresh Attempt with the same Job UID, on_failure and explicit
  kill with a detached descendant. A pidfd confirmed exit before release.
  Killing only a verified test watcher left the reservation and unknown
  state intact after restart. The bounded command wrote its marker once.
  This exercises parts of T05, T80 and T81. It does not simulate a
  voting majority change, lost control grants or multiple machines.
- Two additional linked directories were deliberately group-readable
  and their files group-writable. Each Job and child could only read its
  own input. Attempts to append failed. The original files still verified.
  A separate inaccessible link failed preparation before dispatch and
  remained registered and verifiable. An unapproved GPU request also
  stopped before dispatch.

The coordinating session separately reported a successful AutoDL
CPU smoke run on the earlier tree `23d8679c`. The remote result belongs
to that snapshot only. Extended and physical tests here are separate.

### Reproducing the lab builds

Use a disposable Linux amd64 container or VM with a trusted controller
able to set credentials, replace the supplementary groups and manage
its own files. Reserve unused numeric UID/GID pairs 45101–45116 and
read GID 45120 exclusively for this fixture. It creates a private
`runtime-unix.json` and a fresh topology under `/tmp`. Use an executable
filesystem, a trusted directory accessible to those identities, and
a kernel supporting Landlock ABI 8 or later, openat2, pidfds and child
subreaping. The test expects Bubblewrap to be unavailable. Never weaken
the host or change an existing installation to make the test pass.

```sh
export CGO_ENABLED=0 GOARCH=amd64
tags=gdac_landlock_lab
go build -trimpath -tags "$tags" -o bin/ ./cmd/gdac ./cmd/gdacd
go test -trimpath -tags "$tags" -c -o bin/lltest ./integration
```

Place these three programs together inside the disposable guest. Run
`GDAC_UNIX_LAB=1 ./lltest -test.v -test.run '^TestUnixWorkerLab$' -test.timeout 3m`
there. Add `GDAC_UNIX_NATIVE_EXTENDED=1` for Native lifecycle and fault
tests without uv, or `GDAC_UNIX_EXTENDED=1` for those tests plus venv.
The longer cases deliberately stop their own test processes.

### Physical GPU acceptance candidate

Rebuild all three Go binaries with
`tags=gdac_landlock_lab,gdac_landlock_gpu`. For an explicitly authorized
idle test GPU only, build the C fixture against the **guest** libc and
place it beside the three binaries. The kernel and the driver must
already provide the device files and permissions. The test uses the
installed NVIDIA driver and does not install packages or load modules.

```sh
cc -std=c11 -O2 -Wall -Wextra -Werror -o cuda-check unix_cuda.c -ldl
GDAC_UNIX_LAB=1 GDAC_UNIX_GPU_LAB=1 ./lltest -test.v \
  -test.run '^TestUnixPhysicalWorkerLab$' -test.timeout 3m
```

The fixture source is [unix_cuda.c](integration/testdata/unix_cuda.c).
The physical opt-in requires a loopback Worker, a local identity pool,
a separate build tag and an explicit environment switch. Native can
request one full NVIDIA UUID. The helper cross-checks the kernel minor
and the character-device number before adding a rule on the same file
descriptor. Only the selected card, control and UVM nodes receive NVIDIA
device rights. The command tests direct opens with the visibility hint
removed. It then checks one CUDA-visible device, queries the actual UUID,
runs a small PTX addition kernel and exports the result 42. The harness
compares the returned UUID and device path with the accepted Attempt and
kernel mapping. It checks finalize, release, exported bytes and a newer
VRAM sample within 64 MiB of the initial usage. A single-card success
would still leave denial on other real devices untested.

**Local negative test only.** The dual-tag build and C fixture compiled.
In a disposable guest with synthetic driver metadata and unbacked character
devices, the real CLI submitted a Job to the loopback Worker. Direct open
of the unassigned minor returned EACCES. The selected minor returned
ENXIO because the guest had no driver. The acceptance test correctly
failed instead of reporting CUDA success. No physical device or driver
was used by this development session. Real CUDA, multi-card isolation,
driver behavior through shared control nodes, MIG and GPU venv execution
remain unverified or unsupported.

### Limits and recovery

- Bubblewrap is probed first on the opted-in test Worker. The alternative
  requires an actual identity check and a restricted helper. No retry via
  another backend follows a command or installer failure. Persisted instance
  and session bindings guard recovery. UID claims are deliberately never
  recycled in this experiment. A full pool stops new identities.
- Runtime-managed roots may grant traversal through their own directories.
  The controller does not adjust an external link, published source, host
  ancestor or `/root`. Readable paths must already be reachable. A mapping
  error is separate from package integrity. Input protection does not imply
  a read-only mount or conceal every filesystem attribute.
- A trusted per-Attempt process establishes the common signal scope.
  Separate subreapers own command evidence. Untrusted commands inherit
  no control files or writable log descriptors. A lost owner is never
  silently recreated. Unverified builders are quarantined and may retain
  disk space. Manual investigation may be necessary.
- The experiment does not establish isolation equivalent to namespaces.
  The guest kernel, local administrator, controller, toolchain, reserved
  identities and system executable/library directories are trusted.
  Host-wide metadata, local IPC, networking on older ABIs and resource
  exhaustion need separate assessment. Do not use the experiment as a
  production security boundary.

### Local regression checks

Go 1.27.5 on Linux amd64. With both lab tags, race tests passed in
`internal/runtime`, `internal/executor` and `internal/daemon`. The focused
`TestUnix` runtime cases also passed twenty repetitions under the race
detector. Both the standard and dual-tag `go vet ./...` runs passed.
Both `go test ./...` and `go test -race ./...` passed on the final code,
with 317 top-level passes in 15 packages, including 45 integration cases
in each run. The opt-in `TestNVIDIAProbe` was the only skipped test in
these ordinary builds. The lab entry points require separate build tags.
Formatting checks and `git diff --cached --check` passed.

### GPU command identity during exec

The first physical run reported by the coordinator opened the selected
device but failed at `cuInit(0)` with CUDA error 2. That code alone does
not establish VRAM exhaustion. Trace data showed repeated failures opening
`/proc/self/maps`, among other paths. Allowing that name in the old reaper
would grant the wrong inode.

The dual-tag GPU trial now starts an unprivileged setup process below the
existing reaper, applies Landlock there and uses exec for the command shell.
Only the command PID's maps file receives a new read rule. Neither the
procfs tree nor a PID directory is allowed. No new device is granted.
The reaper still owns launch authorization, child reaping and exit
evidence. The shell reports its own start on a one-byte pipe and closes it
before running the script. A lost handshake does not establish success.

The GPU fixture uses `exec` on its last line to keep that PID for the
CUDA process. It checks the first byte of maps without logging addresses,
and enables `CUDA_LOG_FILE=stderr` for driver diagnostics. The initial
diagnostic snapshot was `d285457c`. The coordinator's two single-card
passes apply to that snapshot. The subsequent framing change was tested
locally without a physical GPU.

The old JSON encoder and decoder left a newline ahead of the grant for
a 512-byte command in a local reproducer. The 511- and 513-byte controls
read `G`. Both private launch pipes now use an eight-byte length followed
by exactly one JSON command. The decoder cannot consume the separate
grant. Check and build requests do not carry a grant and are unchanged.

- `TestUnixCommandProcScope` exercised an isolated subprocess, multiple execs,
  denial of maps for a newly forked shell, closure of the handshake descriptor
  and refusal to run without the grant. An invalid exec argument yielded
  rejection without a start. It used no physical devices.
- `TestUnixLaunchFraming` checked seven command sizes from 511 to 65536
  bytes, including one-byte reads and a grant in the same buffer.
  `TestUnixRejectBadFrames` rejected short writes, inconsistent lengths,
  truncated data and invalid JSON.
- `TestUnixWorkerLab` passed in a disposable QEMU guest in 50.47 s.
  This included pause and resume, descendant supervision, and retaining
  the allocation after watcher loss and Worker restart.
- The isolated VM with synthetic character devices reached the C fixture
  with readable self maps. The unassigned node still returned EACCES. The
  approved but unbacked node returned ENXIO as expected. This negative
  run of `TestUnixPhysicalWorkerLab` failed as expected with a recorded
  start and exit 1. This cannot establish actual CUDA initialization.
- A temporary VM-only fixture ran three synthetic GPU Jobs through the
  loopback Worker. Same-PID replacement exited 0 and finalized. A missing
  executable after shell start exited 127 despite fake receipts printed
  to stdout. A foreground shell exited 37 and a detached child completed
  before release. Both failures ran `on_failure`. Each Job had one Attempt
  and released its allocation. The synthetic driver and fixture are not
  shipped.
- The rule follows one inode. A forked process does not gain its own maps.
  A descendant may retain access to the original command's maps if normal
  Unix permissions permit it. This experiment does not provide general
  multiprocess CUDA support or write access to thread names.

Both `go test -timeout=25m ./...` and `go test -race -timeout=25m ./...`
passed 320 top-level tests across 15 packages, including 45 integration
tests each. Only the opt-in physical `TestNVIDIAProbe` was skipped.
The dual-tag race runs passed for runtime, executor and daemon. The
three focused launch and policy tests passed five consecutive race
runs. Default and dual-tag `go vet ./...` passed.

### Python subprocesses in real Unix Worker sessions

The optional `TestUnixPythonWorkerLab` uses the same disposable lab and
prebuilt CPU binaries as `TestUnixWorkerLab`. The guest needs system
CPython and uv. Run inside that guest only.

```sh
GDAC_UNIX_LAB=1 GDAC_UNIX_PYTHON_LAB=1 ./lltest -test.v \
  -test.run '^TestUnixPythonWorkerLab$' -test.timeout 3m
```

Two real CLI submissions in an isolated QEMU guest used a virtual Worker,
Native and a read-only venv. Each ran its own Python 3.15.3 script under
the Job UID in its private scratch directory and released one Attempt.
The final embedded fixture passed in 21.77 s. A pass includes the expected
denials below.

- Threads, subprocesses, and explicit `fork` and `spawn` with a simple
  `Process` wrote their own result markers. CPU commands and children
  could not read their own maps or status.
- Both the default context and explicit `forkserver` failed to start a
  process. The socket path built from the real 103–104 byte scratch
  paths exceeded the Unix socket length limit. Binding a short relative
  name inside the same writable directory failed with EACCES. Shortening
  TMPDIR alone cannot fix this. See the [Python start method
  changes](https://docs.python.org/3/library/multiprocessing.html#contexts-and-start-methods)
  and [Landlock socket creation](https://man7.org/linux/man-pages/man7/landlock.7.html).

Additional temporary VM probes used the same Worker setup. With a
guest-only tmpfs at `/dev/shm`, a spawn-context `SimpleQueue` and a
one-worker `Pool` both failed on lock creation with EACCES in both
environments. A separate synthetic NVIDIA fixture exercised Native via
the GPU launcher without a driver or actual hardware. Only the main
Python process and its thread could read their own maps. Subprocess,
fork and spawn children could not. A diagnostic replacing just the
forkserver address with a short relative name reproduced EACCES at
bind. These temporary variations are not shipped.

No socket or semaphore permissions, path mappings, default Python
start methods or Runtime selection rules changed. Multiprocess training,
framework data loaders and multi-GPU isolation remain unverified.

### Disposable Worker IPC experiment

Research against `1773a575` only. No shipping code, permissions, or
default behavior changed. The temporary `worker-ipc-replay.tar.gz` kit
contains the guest-only diff, VM init programs, replay script and logs.
Its SHA-256 is `8e87966edcf5103fb5360eb29217405f12a5fdbab212edbcdbfd4254d47fd37a`.
Review the kit and run `bash /path/to/worker-ipc-replay/replay.sh` as a
non-root user from a checkout containing the base commit. The individual
VM runs below completed. The combined script passed shell syntax checks
and its diff reproduced the fixture source from the base archive. The
combined script was not itself run end to end.

#### Worker dispatch and Python

Linux 7.3.9, Landlock ABI 11, CPython 3.15.3, QEMU TCG with no network
interface or host shares. A loopback voter and a virtual Worker dispatched
real Native and read-only venv Jobs. The fixture wrote a script in the
Attempt's scratch, changed into it, and used `python -ISB`. No Python
internals or application code were patched. Each configuration ran both
environments and checked one released Attempt per submission.

- **Short path only.** An alias under a controller-owned parent
  shortened `TMPDIR` to 38 bytes. It resolved to the same 103–104 byte
  directory as `GDAC_TMP`. A forkserver Process still failed at
  `listener.bind` with EACCES. SimpleQueue and Pool failed at SemLock.
- **Short path and socket creation.** Add `MAKE_SOCK` only on the actual
  scratch inode. Keep `RESOLVE_UNIX` handled with no allow rule. A
  forkserver Process ran, returned 42 through a file and exited cleanly.
  SimpleQueue and Pool still failed at SemLock. Socket creation in
  outputs and shared /tmp remained denied.
- **Private mount.** The guest's trusted per-Attempt broker started
  in a new mount namespace with private propagation before any command.
  A fresh nodev, nosuid, noexec tmpfs at /dev/shm was limited to 4 MiB
  and 256 inodes, owned by the Job UID with mode 0700. Only that mount
  received list, read, write, create/remove regular file and refer
  rights. These are tested permissions, not a minimum. This trial also
  allowed socket lookup under the real scratch directory. Both
  forkserver and spawn passed SimpleQueue send/receive and a one-worker
  Pool returning 42. The guest's original /dev/shm retained its single
  canary. No shared host directory was exposed.

#### Cross-command and cross-Job checks

The initial peer rig timed out with the default single CPU-only slot.
The overlap checks used two virtual CPU-only slots. Two Native Jobs
ran concurrently as UIDs 45101 and 45102. Each bound the same socket
basename in its own scratch. The second could not connect to the first
even with a mode-0666 socket, or to an unrelated mode-0666 guest socket.
The private-mount case wrote the same /dev/shm filename independently
and checked that the first Attempt's interrupt still read its own value.

| Rules on scratch only | Separately launched interrupt | Pause and resume |
| --- | --- | --- |
| MAKE_SOCK | Connection denied as expected | Fresh scratch |
| MAKE_SOCK and RESOLVE_UNIX | Request and reply verified | Fresh scratch |
| Both plus private mount | Request, reply and private marker verified | Fresh scratch and mount |

All three cases passed. Repeated commands in one Attempt share a
signal scope, but each has a separate filesystem domain. Forkserver
children within one command did not need the extra lookup grant.

#### ABI and deployment limits

A separate guest-only control applied the ABI 8 and 9 filesystem rights
masks to two low-privilege processes on the **same ABI 11 kernel**.
Each tried stream connect and datagram send to synthetic listeners.
Both masks denied a peer's private directory and an external abstract
socket. The ABI 8 mask allowed both operations on the public pathname
socket. Adding the ABI 9 lookup restriction denied both. No new socket
creation rights were needed to demonstrate the difference. This is a
rights-mask comparison, not an ABI 8 kernel run. See the [Landlock
ABI notes](https://docs.kernel.org/next/userspace-api/landlock.html).

For a strict external IPC boundary, require a working pathname lookup
restriction or independently verified isolation. UID separation alone
does not protect public sockets. A short alias must remain controller
owned, tied to the exact Attempt and available through the final hook.
Keep it on inconclusive supervision and reconcile before removal.
For [named POSIX semaphores](https://man7.org/linux/man-pages/man7/sem_overview.7.html),
the private mount requires capabilities the restricted Worker may lack.
Never grant broad rights on a shared /dev/shm as a fallback. Without
a verified private backing store the tested subset is plain Process,
not general queues, pools, SharedMemory or framework data loaders.
No rental, physical GPU, malicious peer or production recovery test
was performed in this experiment.

### Two-root IPC control without mount privileges

This separate CPU-only fixture used QEMU TCG, Linux 7.3.9 with Landlock
ABI 11 and the ABI 8 rights mask, and system CPython 3.15.3. No GDAC
deployment or Runtime change was involved. This was a test of conditional
feasibility, not an ABI 8 kernel run or an isolation certification.

- An initramfs provided two independent minimal trees on one filesystem,
  including the interpreter, system libraries, /dev/null and ordinary
  directories for /job/tmp and /dev/shm. No guest mount, unshare or
  namespace setup was needed. There was no /proc, /sys, GPU, external
  package, shared host filesystem or network interface.
- Before preparing either workload the guest removed SYS_ADMIN from
  all capability sets. The trusted child retained only SYS_CHROOT,
  SETUID and SETGID. The negative control without SYS_CHROOT got EPERM.
  Each successful child closed inherited descriptors, changed root
  and cwd, dropped capabilities and supplementary groups, and installed
  Landlock under no_new_privs. The interpreter checked the identity,
  empty capability sets, stdin and logging pipes, and no other open FDs.
- Both control UIDs connected to a synthetic public socket outside the
  roots. Inside, the same path, a relative path and a symlink returned
  ENOENT. Landlock separately denied a readable in-root file with EACCES.
  The root change and Landlock address different parts of the contract.
- The initial 0700 Job-owned scratch prevented the supervisor from
  observing readiness. Root-owned mode 0770 with the distinct Job GIDs
  fixed the fixture without restoring DAC override. The supervisor saw
  concurrent markers with distinct inodes and owners on one filesystem.
  Both Jobs bound the same private socket pathname. Both forkserver
  and spawn passed Process with peer PID/UID/GID checks, SimpleQueue
  and a one-worker Pool for each UID. Unmodified Python returned 42.

The temporary `two-root-ipc.tar.gz` kit includes guest source, scripts,
the test workload and verified log. SHA-256
`8a8b5db4e2ddd29b299562c50e25c8e5c159db79b19a44cd6870d3854a60ef5a`.
Extract privately as a non-root user on the matching system, check
`sha256sum -c SHA256SUMS` and run `bash run.sh`. The final source passed
both the original run and a clean rebuild from the extracted archive.

The cost is provisioning a complete protected tree and keeping it valid
through execution and cleanup. Absolute links cannot import external
packages. This does not show how to map arbitrary inputs, venv paths,
driver libraries, devices or per-process procfs safely. No hostile
filesystem mutation, lifecycle recovery, quota enforcement, CUDA,
framework workloads or actual restricted provider policy was tested.
Do not use [chroot alone](https://man7.org/linux/man-pages/man2/chroot.2.html)
as a security boundary.

## Local Native setup and CPU-only Unix execution

This supersedes the CPU build instructions in the earlier Unix lab
record. The ordinary Linux binaries now include an opt-in CPU path for
Native and venv. Docker continues to use its own engine. This mode is
for mutually trusted operators on a dedicated host. It does not attempt
to isolate hostile code or protect a host from its administrator.

### Local administrator contract

`gdac runtime setup native [--dir NODE_DIR] [--json]` performs probes
without enabling anything. Use the normal node directory selection
(including `GDAC_NODE_DIR`) or put `--dir` after `native`. The command
runs locally on a Compute or Worker. The TUI and `--via` cannot enable it.
The example IDs below are reserved for a **disposable fixture only**.

```sh
gdac runtime setup native --dir "$NODE_DIR" --allow-unix \
  --uid-range 45101-45116 --read-gid 45120 --json
gdac runtime setup native --dir "$NODE_DIR" --json
```

- A root administrator reserves 1–4096 mapped UID/GID pairs and a
  separate supplementary read GID, all in 10000–65533. The same numbers
  must be unavailable to other local accounts, services and deployments.
  Local passwd/group records and kernel maps are checked. The operator
  remains responsible for external identity providers. No OS account is
  created. A lease is taken during preparation and stays with the Job,
  even if a later mapping check fails. There is no automatic recycling.
- Use a dedicated root-owned node directory with trusted ancestors and
  executable binaries accessible to the pool. The read group must be
  able to traverse the path and read declared external inputs. The CLI
  does not retag arbitrary paths. The Runtime sets access on its own
  managed directories, new object staging trees and fresh environments.
  Existing object contents, external links and in-place publications
  are not recursively retagged. An inaccessible input blocks preparation
  without declaring the replica corrupt.
- The first successful authorization creates a private local
  `runtime-native.json` with no replacement. Restart the root-run daemon
  manually after first enabling. Repeating setup with the same range
  rechecks it and reports `changed=false`. A conflicting range fails.
  JSON reports `runtime`, `node`, `backend`, `unix_allowed`, `changed`,
  `diagnostics` and, when configured, `uid_range`, `read_gid`,
  `landlock_abi` and `unix_ipc`.
- A successful Bubblewrap preflight takes precedence. Only absence or a
  recognized namespace capability failure can select Unix. Installation
  failures and command failures are never retried on another backend.
  An existing Unix instance needs its original identity and binding.
  A missing lease, lost session or incomplete evidence does not
  authorize replay. The Linux helper needs Landlock ABI 8 or newer,
  credential changes, process supervision and root access to its managed
  files. The Unix venv builder uses offline uv and a private cache.
- Job commands can use TCP, including loopback. The short `TMPDIR` alias
  points to the Attempt scratch directory. `GDAC_TMP` retains its full
  path. A fresh Attempt gets a new alias. ABI 8 relies on Unix permissions
  for external pathname sockets. On ABI 9 and later only private scratch
  gets pathname socket resolution. Do not expose sensitive services on
  accessible local ports or writable public sockets.
- `private-shm` creates a 64 MiB tmpfs in a private mount namespace per
  Attempt. `private-sockets` never grants access to host shared memory.
  Without a private mount, Python multiprocessing primitives that need
  named POSIX semaphores remain unsupported. A failed configured mount
  cannot fall back to shared host storage. This is separate from GPU
  approval and does not grant access to physical devices.

### CPU verification and replay

Build untagged clients and daemons. Only the integration test binary
needs the lab tag. In an isolated disposable guest with the fixture IDs
reserved, a working root controller, no usable Bubblewrap, accessible
binaries and no existing GDAC installation, run the three binaries side
by side. Do not use a personal or production node.

```sh
export CGO_ENABLED=0 GOARCH=amd64
go build -trimpath -o bin/ ./cmd/gdac ./cmd/gdacd
go test -trimpath -c -tags gdac_landlock_lab -o bin/lltest ./integration
# Inside the disposable CPU guest, in the directory with all three binaries
GDAC_UNIX_LAB=1 ./lltest -test.v -test.run '^TestUnixWorkerLab$' -test.timeout 4m
```

Use `GDAC_UNIX_NATIVE_EXTENDED=1` for Native lifecycle coverage or
`GDAC_UNIX_EXTENDED=1` for the longer variant with system Python and uv.
For Python IPC coverage use `GDAC_UNIX_LAB=1 GDAC_UNIX_PYTHON_LAB=1` and
`-test.run '^TestUnix(PythonWorker|IPC)Lab$'`. This fixture expects
`/usr/bin/python3`. These are opt-in tests with synthetic data and
ephemeral loopback nodes. No physical GPU is used.

The [offline replay](integration/testdata/unix_lab/replay.sh) assembles a
minimal QEMU image with system binaries and a private loopback interface.
Run it as a regular user from the repository root on Fedora x86-64 with
a readable boot kernel, QEMU TCG, cpio, CPython 3.15, uv and cached Go
modules. The script prints the private temporary directory containing
the guest image and logs. Select individual profiles or omit the arguments
for all three.

```sh
bash integration/testdata/unix_lab/replay.sh limited private lifecycle
```

An early fixture dropped a capability on an unpinned Go thread.
A separate replay unexpectedly obtained a private mount. Discard that
fixture as evidence of the restricted case. The updated guest locks
the OS thread before dropping `CAP_SYS_ADMIN` and starting the child.
With `GDAC_UNIX_LAB_IPC` set by the fixture, the test child reads
`/proc/self/status` and asserts both `CapBnd` and `CapEff`, then checks
the actual setup report. The variable cannot select a backend.

- Three limited guest runs verified `CapBnd=CapEff=000001ffffdfffff`
  with the bit clear and `private-sockets`. The privileged control
  verified `000001ffffffffff` with the bit set and `private-shm`.
  All used Landlock ABI 11 and CPython 3.15.3. Native and venv both ran
  threads, subprocess, default forkserver, fork, spawn and TCP loopback.
  Forkserver and spawn SimpleQueue and Pool passed in private shared
  memory. Without it the semaphore attempts failed with `EACCES`.
- Jobs with UIDs 45101 and 45102 ran concurrently. The
  second Job could not open the first Job's socket or output, a synthetic
  key, node configuration or a world-writable external socket. The
  interrupt command reached its own Job's socket. Resume saw fresh
  scratch and no prior IPC state.
- The two-node virtual Worker lab used the CLI for check, link, import,
  submission and export. It verified read-only inputs, child paths,
  finalize, failure hooks, shared and writable venv cases, Worker restart,
  pause and resume, detached-child termination before release, mapping
  failure and GPU denial before dispatch. A deliberately lost watcher
  retained unknown execution and the allocation after restart. This
  covers portions of T05, T07, T80, T81 and T89.

### Separate GPU experiment

Only the double-tagged loopback experiment described under
[Physical GPU acceptance candidate](#physical-gpu-acceptance-candidate)
can use the Unix NVIDIA path. Rebuild all three binaries with both tags,
compile the C fixture for the guest libc, and keep the physical experiment
in a separate directory. The lab uses its own `runtime-unix.json`.
`--allow-unix` never grants Unix GPU access. The local checks compiled
both builds and the C fixture without accessing a GPU. The later
[AutoDL retest](#autodl-retest-with-local-setup-and-one-gpu) records
the physical result separately from the virtual GPU rejection test.

### Consolidated replay and local checks

The committed script ran all three profiles with the ordinary client
and daemon. The limited replay passed the concurrent IPC and Python
tests in 13.77 s and 27.59 s. The private mount profile passed the same
tests in 12.66 s and 30.84 s. The extended lifecycle test passed in
51.01 s. These are guest test durations under emulation. The test
programs were rebuilt with -trimpath and -buildvcs=false. Disk images
were disposable.

Both ordinary and dual-tagged `go vet ./...` passed, as did vet of the
guest init. The race detector passed on the dual-tagged Runtime, daemon,
executor and CLI packages. Ten repeated race runs of focused setup,
preflight, alias and identity tests passed. The sandbox initially
denied loopback sockets. Full suites used local loopback, temporary
storage, offline dependencies and virtual resources.

`go test ./...` and `go test -race ./...` each passed 326 top-level
tests in 15 packages, including 45 integration tests. The only skip
in each suite was the opt-in physical `TestNVIDIAProbe`. The explicit
guest profiles above run separately from those totals.

## Native Unix Worker with an explicitly approved NVIDIA GPU

This supersedes the dual-tag-only limit in the earlier laboratory notes.
The ordinary Linux builds retain the Bubblewrap preference. Enabling Unix
by itself still only authorizes CPU workloads. On a dedicated physical
Worker a local root administrator can bind a single full NVIDIA GPU
after completing the identity-pool setup above.

```sh
gdac runtime setup native --dir "$NODE_DIR" --allow-unix-gpu "$GPU_UUID" --json
gdac runtime setup native --dir "$NODE_DIR" --json
```

- Supply a complete `GPU-...` UUID. First approval requires exactly one
  visible numbered device matching the driver minor and one matching
  NVIDIA inventory row. MIG must be disabled or reported as unsupported.
  The compute-process list must be empty. The initial `memory.used`
  sample may be at most 64 MiB. This deliberately narrow idle criterion
  is for dedicated workers. A device running a display server or other
  workloads may be unsuitable.
- Setup checks the device mapping as a low-privilege Job identity. It
  does not initialize CUDA. The administrator grants the identity pool
  and card in separate calls. Restart the daemon manually after setup.
  `runtime-native-gpu.json` binds the UUID, idle MiB and local CPU policy.
  It uses the same private atomic creation rules as `runtime-native.json`.
  Repeating setup cannot change the device or raise the idle baseline.
  The report adds `unix_gpu` and `unix_gpu_idle_mib` when configured.
- Dedicated checks resolve `nvidia-smi` from `/usr/bin`, `/usr/local/nvidia/bin`,
  `/usr/local/bin` or `/bin` and run it with a fixed environment. The existing
  resource sampler still requires the utility on the daemon's PATH.
  Require `exclusive="gpu"` or `exclusive="node"` and one matching card.
  The instance and session seal the local policy. A reconstructed
  Attempt must still match its committed device list and the current
  host authorization. Unix venv GPU execution, MIG, multiple physical
  GPUs, sharing one GPU between Jobs and silent backend migration are
  outside this path.
- Use `exec` to start the single CUDA process, including on resume. For
  PyTorch use `num_workers=0`. A Python tree and training script can be
  supplied by ordinary declared read-only Package inputs. There is no
  implicit host prefix. Each command maps only its own process's maps
  inode. A newly forked process lacks its own maps permission. This is
  a supported workload shape. GDAC does not enforce a process count.
  Keep the existing trusted-team and dedicated-host assumptions.
- The controller checks idle evidence before admitting the main command
  and after the supervised session ends. The interrupt must run while
  the main program can still be using the GPU. Hooks therefore use
  the same scoped device grants without an idle prerequisite. Evidence
  of live compute processes, memory above the original baseline, a
  changed local grant or a failed query blocks release. No blind replay
  occurs after loss of execution evidence. The scheduler and its
  ordinary capacity checks are unchanged.

### Offline and opt-in verification

```sh
bash integration/testdata/unix_lab/replay.sh gpu
bash integration/testdata/unix_lab/replay.sh limited private lifecycle
```

Only PID 1 in the disposable networkless QEMU guest creates the GPU
fixture. It supplies synthetic driver files, character-device identities
and CLI responses. There is no hardware passthrough, CUDA call or test
bypass in the product binaries. The test child verifies the absence of
`CAP_SYS_ADMIN` in its effective and bounding sets. The `gpu` profile
uses real CLI and daemon processes on loopback. The ordinary binaries
also work with `GDAC_REPLAY_BIN` pointing to a prebuilt pair.

The offline run used Linux Landlock ABI 11 and CPython 3.15.3. The
first full `gpu` replay of the prebuilt ordinary binaries passed in
58.09 s of guest test time. It verified the complete UUID with device
minor 2, consumer `[N/A]` MIG reporting, repeat approval, refusal of
replacement and shared jobs, a Python `exec` with its own maps readable,
denials for other maps, environment and undeclared files, immutable
linked input, output export, Worker restart, interrupt during occupancy,
manual pause and resume with the same UID, cancellation, forced stop,
automatic preemption and recovery, finalize and failure hooks.
A competing exclusive Job waited through process, memory and failed
sample barriers and an authorization change across restart. Restoring
the original authorization let it run. Loss of the watcher retained the
allocation as unknown across restart without replay. CPU, venv and IPC
replays passed in `limited` and `private`, and the extended CPU lifecycle
passed in `lifecycle`.

An opt-in hardware fixture was compiled only. Rebuild the C probe with
the target libc. Use a disposable, idle, single-card Worker with the
reserved IDs described above, no Bubblewrap support, no legacy opt-in
variables and a directory that the low-privilege identities can traverse.
The two product binaries use ordinary builds. Only the test driver needs
a lab tag. It creates a fresh local voter and Worker, then performs
both setup calls, checks a CUDA result and UUID, and exports output.

```sh
CGO_ENABLED=0 go build -o "$LAB/" ./cmd/gdac ./cmd/gdacd
CGO_ENABLED=0 go test -c -tags gdac_landlock_lab -o "$LAB/lltest" ./integration
cc -O2 -o "$LAB/cuda-check" integration/testdata/unix_cuda.c -ldl
GDAC_UNIX_LAB=1 GDAC_UNIX_APPROVED_GPU_LAB="$GPU_UUID" \
  "$LAB/lltest" -test.v -test.run '^TestUnixApprovedGPUWorkerLab$' -test.timeout 4m
```

This change has no physical CUDA or PyTorch training result. The
synthetic test cannot verify driver initialization, actual device I/O,
process visibility in a rental container or VRAM cleanup by a driver.
The historical dual-tag CUDA result does not cover this build.
Single-process PyTorch training, checkpoint, resume, cleanup and export
on the target image remain release checks.

A second replay of the ordinary static builds on the final fixtures
passed the CPU lifecycle in 46.60 s and the synthetic GPU profile in
56.21 s of guest test time. Go 1.27.5 passed vet for ordinary and
dual-tagged packages and the guest init. The dual-tagged Runtime,
daemon, executor and CLI race tests passed. Ten focused race runs of
setup, device mapping, GPU bindings, execution scope and allocation
checks passed. Both hardware test harnesses and the C probe compiled.

Both `go test ./...` and `go test -race ./...` passed 330 top-level
tests across 15 packages, including 46 integration tests in each run.
Only the opt-in physical `TestNVIDIAProbe` was skipped. The runs used
offline dependencies, temporary directories, loopback and virtual
resources. Tagged guest runs are separate from those totals.
