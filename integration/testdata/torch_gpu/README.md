# Native training on a disposable Worker (T91h)

Use ordinary Linux builds of `gdac` and `gdacd` from the same revision.
The controller only needs Python 3. The job interpreter needs PyTorch.
The test creates a temporary voter and Worker on loopback, links its
own trainer and runs six jobs. It uses synthetic data and doesn't join
an existing GDAC network.

## Rehearse on the CPU

Run as a regular user on a Bubblewrap host. From the repository root,
with the binaries in `bin/` and PyTorch available to the job's `python3`,
run

```sh
python3 -IB integration/testdata/torch_gpu/run.py --bin ./bin --cpu
```

The Worker advertises virtual GPU capacity to exercise scheduling. The
trainer uses the CPU. A pass covers Python, checkpointing and the job
lifecycle. It gives no evidence about CUDA, device access or Unix UIDs.

## Test the Unix GPU path

Use a fresh, trusted, disposable machine without working Bubblewrap.
Reserve UID/GID pairs 45101 through 45116 and read GID 45120 for this
test alone. The controller runs as root. The job runs under an assigned
identity. Place the binaries and any linked Python tree where those
identities can reach them. Leave home directories private.

The Worker needs one idle, dedicated, full NVIDIA GPU, at least 2 GiB
of schedulable RAM and 2 GiB of VRAM. Confirm the device UUID and idle
state on the machine. Stop if it has other users or workloads.

```sh
nvidia-smi --query-gpu=uuid,name,memory.used,mig.mode.current --format=csv
nvidia-smi --query-compute-apps=gpu_uuid,pid --format=csv
```

Replace `GPU-UUID` with the full UUID. The controller enables
`allow_unsandboxed` on its temporary Worker and checks Native before
and after startup. This fixture checks the idle GPU and the assigned
UUID independently. A different backend or an unexpected GPU stops
the test.

The Unix backend uses host permissions. The job can access other readable
files, writable directories and devices. Keep credentials private and
give the job group read-only access to linked inputs. Only use trusted code
on a dedicated test host.

```sh
python3 -IB integration/testdata/torch_gpu/run.py --bin ./bin --unix-gpu GPU-UUID
```

In either mode, use `--python-tree /path/to/test-python` to link a
dedicated, self-contained Python distribution as a read-only input.
Use a real `bin/python3`, regular files and directories, with no
symlinks, secrets or dependencies on a private home directory. Both
nodes hash the tree. The test never changes its permissions. For a
system installation, `--python` and `--pythonpath` select paths that must
already be accessible inside the job.

## Read the result

The reference job trains a linear model for eight batches with SGD and
momentum. A second job pauses halfway. A third yields to a higher
priority job. Both resume from their saved model and optimizer, visit
all 32 samples in order and finish with the reference parameters and
momentum buffers.
Successful jobs finalize once. The last two jobs test cooperative
cancel and forced termination.

The GPU test also compares the driver's UUID to the allocation, checks
for a live compute process at the midpoint and samples the idle card
after release. It uses a single CUDA process and `num_workers=0`.
An unobservable process list can prevent verification in a container.
Record that limitation and investigate before accepting the run.

On success the controller removes its temporary deployment. On error
it stops its daemons and keeps the printed directory for inspection.
Check for surviving workloads before reusing the card. Treat the
directory as private because it contains test credentials. Destroy
the temporary deployment when the investigation is complete.
