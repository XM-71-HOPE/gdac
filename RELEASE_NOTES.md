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

After enrolling the worker, run `gdac runtime setup native` on that
machine before starting its daemon. It checks the local execution
environment without queuing a job or changing the configuration.

Native and venv prefer Bubblewrap. Where it can't run, the local
administrator can enable dedicated Unix identities and Landlock for
CPU jobs. If the report says `private-sockets`, Python pools and queues
that need POSIX semaphores won't work.

**Experimental single-GPU option.** On a physical Worker with one
dedicated NVIDIA GPU, the administrator can separately authorize its
UUID. Use Native, exclusive access and `exec` for one CUDA process.
GPU jobs using venv still need Bubblewrap. Follow the
[setup guide](website/src/content/docs/guides/runtime-setup.md)
and test a small calculation first. Setup checks device access without
running your training environment.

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
