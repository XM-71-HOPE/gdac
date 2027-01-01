# GDAC v0.1.0-beta.1

This prerelease adds a way to repeat an experiment on the same GPUs,
accounts for container memory limits and lets you read long job details
in the terminal. You can also check a worker's runtime before sending it
any data.

## Run a comparison on the same cards

Suppose you have two versions of a training script. You'd like to run
them on the same hardware, but you don't yet know which cards will be
free. Submit the baseline and use its job ID in the comparison.

```sh
gdac submit baseline.toml
gdac submit comparison.toml --gpu-same-as JOB_ID --require JOB_ID:success
```

Replace both occurrences of `JOB_ID` with the ID from the first command.
`--gpu-same-as` follows the node and **all** the physical GPUs used at
the first confirmed start. The comparison has its own memory requirements.
Omit `--require JOB_ID:success` if the jobs may run together.

To return a job to its own original GPUs after a manual pause, submit it
with `--gpu-same-as self`. Pausing still gives up the reservation. You may
have to wait for those cards again.

## Check a rented worker

Compute and Worker nodes check Native, venv and Docker when they
start. The built-in runtimes need no setup. To refresh the local
report, run `gdac runtime check --all`. Use `gdac node inspect NODE`
to read it from another machine. A missing runtime can rule out a
node before GDAC transfers your dataset.

Native and venv prefer Bubblewrap. On a trusted host that can't use
it, a local administrator can opt into [Unix execution](website/src/content/docs/guides/runtime-setup.md).
Jobs run under separate Unix identities. Linked files keep their host
permissions and jobs must respect GPU assignments. This option is
off by default. Earlier experimental grants don't enable it.

Resuming a job still requires its original backend. If that backend
is temporarily unavailable, GDAC waits. After repairing it, run
`gdac runtime check NAME` on the original node.

When running in a container, GDAC now accounts for visible cgroup memory
limits and usage. A job that used to fit on paper may now wait for RAM.
Check the node's budget with `gdac node inspect NODE`.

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

Linux x86-64 and ARM64 builds come as DEB, RPM and portable archives.
Verify the file against the accompanying `SHA256SUMS`. Packages are
unsigned. The package manager displays `0.1.0~beta.1-1`. Both executables
report `v0.1.0-beta.1` in a tagged build.
