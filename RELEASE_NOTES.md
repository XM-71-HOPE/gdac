# GDAC v0.1.0-beta.1

You can now queue two experiments on the same GPUs before you know
which cards will be free. Beta 1 also checks runtimes at startup,
accounts for container memory limits and lets you expand long fields
in the terminal dashboard.

**Upgrading from Alpha 4?** Schedule a [network-wide restart](#upgrade-from-alpha-4).
If your scripts use absolute paths under `/job`, check them before
trying the new Unix backend.

## Run a comparison on the same cards

Suppose you have two versions of a training script. You'd like to run
them on the same GPUs, but you don't yet know which cards will be
free. Submit the baseline and use its job ID in the comparison.

```sh
gdac submit baseline.toml
gdac submit comparison.toml --gpu-same-as JOB_ID --require JOB_ID:success
```

Replace both occurrences of `JOB_ID` with the ID from the first command.
GDAC records the exact GPU set at the baseline's first confirmed start.
If the baseline starts on cards 1 and 2 and later resumes on cards 3 and 4,
the comparison still requires cards 1 and 2 on the original node.
The comparison has its own memory requirements.
Omit `--require JOB_ID:success` if the jobs may run together.

To return a job to its own original GPUs after a manual pause, submit it
with `--gpu-same-as self`. Pausing still gives up the reservation. You may
have to wait for those cards again.

## Check a rented worker

Make sure the worker can reach the voting nodes at their advertised
addresses. The client needs a route to the worker to read logs and
collect outputs. GDAC doesn't set up an SSH tunnel.

Compute and Worker nodes check Native, venv and Docker when they
start. The built-in runtimes need no setup. To refresh the local
report, run `gdac runtime check --all`. Use `gdac node inspect NODE`
to read it from another machine. A missing runtime can rule out a
node before GDAC transfers your dataset.

Native and venv prefer Bubblewrap. On a trusted host that can't use
it, a local administrator can opt into [Unix execution](website/src/content/docs/guides/runtime-setup.md).
Jobs run under separate Unix identities and can read other files
those identities can access. Linked files keep their host permissions.
Jobs must respect GPU assignments. Enable this option only on machines
where you trust the users and the code they run. It is off by default.

Resuming a job still requires its original backend. If that backend
is temporarily unavailable, GDAC waits. After repairing it, run
`gdac runtime check NAME` on the original node.

The Unix backend can now start jobs on hosts that block `close_range`
if it can verify each file descriptor individually.

## Read memory reports in containers

When running in a container, GDAC now accounts for visible cgroup memory
limits and usage. A job that used to fit on paper may now wait for RAM.
Check the node's budget with `gdac node inspect NODE`.

Some containers let GDAC read the node's memory usage but hide individual
processes. In that case `gdac job JOB` shows a lower bound or `unknown`
for RAM. Scripts should check `measured.ram_status` before using a job's
RAM sample. See [memory reporting](OPERATIONS.md#host-ram-inside-containers).

## Read long fields in the dashboard

Open job or node details with `l`. Use uppercase `J` and `K` to select a
field, then press Space to expand it. Scroll with `u` and `d`. The old
**Auto-copy** label now reads **Auto-transfer**. Its behavior is unchanged.

## Upgrade from Alpha 4

Follow the [network upgrade procedure](OPERATIONS.md#upgrade-a-network).
Stop submissions and let important work finish. Stop all daemons before
replacing the client and daemon on every host. Check both versions,
then start the voting nodes first. Installation leaves daemons stopped.

If a script hard-codes `/job`, use `inputs/`, `outputs/` and `tmp/` from
the initial directory. After changing directories, use `"$GDAC_INPUTS"`,
`"$GDAC_OUTPUTS"` and `"$GDAC_TMP"`. The Unix backend uses host paths.

## Downloads

Linux x86-64 and ARM64 builds come as DEB, RPM and portable archives.
Verify the file against the accompanying `SHA256SUMS`. Packages are
unsigned. The package manager displays `0.1.0~beta.1-1`. Both executables
report `v0.1.0-beta.1` in a tagged build. See the
[installation guide](website/src/content/docs/installation.md) for filenames
and verification commands.
