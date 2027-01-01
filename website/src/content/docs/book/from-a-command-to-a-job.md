---
title: From a Command to a Job
description: Submit two training runs at different learning rates. Keep the code and dataset fixed while leaving the choice of machine to GDAC.
---

On your workstation, you can start training from Project A's directory.

```sh
python train.py --data /data/project-a --lr 0.0001
```

Python looks for `train.py` in the current directory. The absolute
path `/data/project-a` works from any directory on the workstation, but
it still depends on the machine. On the lab server the same dataset
lives in `/mnt/ssd/project-a`.

We'd like to try two learning rates. Either machine will do, as long
as both runs use the same code revision and dataset version.

## A working directory for each run

We'll submit each run to GDAC as a separate **job**. GDAC chooses a
machine, or **node**, for each job and sets up a working directory
there. We get to choose the names our program will use inside it.

We've registered the code and the dataset as separate
[packages](/gdac/book/working-with-packages/) so we can choose a
version of each independently.

| Package version | Name in this job | Path the trainer uses |
| --- | --- | --- |
| `projects/a@0.7.1` | `code` | `inputs/code/train.py` |
| `datasets/project-a@1.3.0` | `dataset` | `inputs/dataset` |

Now we can use the same command on either node.

```sh
python inputs/code/train.py --data inputs/dataset --lr 0.0001
```

Treat the two directories under `inputs/` as read-only. Each job also gets
its own writable `outputs/` directory. Both runs can save a checkpoint
as `outputs/latest.pt`, even if they run side by side on the same node.

You can see the working directory for yourself on Alpha 4 or later.
Try `gdac submit --ram 1GiB -- 'pwd'` and read the log with
`gdac logs JOB_ID`. On Alpha 4 you'll see `/job`, even if you submitted
the command from Project A's directory on the very same machine.

The [short form](/gdac/reference/commands/#submit-a-script-alpha-4) works
well for `pwd`. Our trainer also needs those two packages, so we'll put
their names and versions in a file along with the command.

## The job file

Here is `train.toml` for the first run. It uses Project A's own
scripts. For now, assume the two packages are already available and
both nodes have Python and the training libraries installed. The
next two chapters cover setting those up. If you want a self-contained
example to try right away, [Your First Job](/gdac/your-first-job/)
runs a shell command on a private node.

```toml
name = "train-low-lr"

[requires]
ram = "24 GiB"

[requires.gpu]
vram = "12 GiB"

[requires.package]
code = { name = "projects/a", version = "0.7.1" }
dataset = { name = "datasets/project-a", version = "1.3.0" }

[commands]
start = "python inputs/code/train.py --data inputs/dataset --lr 0.0001"
interrupt = "python inputs/code/checkpoint.py"
resume = "python inputs/code/train.py --data inputs/dataset --resume"
```

The first two tables ask for 24 GiB of host RAM and 12 GiB of VRAM
on a single GPU. A node with two 8 GiB cards can't run this job, even
if both are idle.

Under `[requires.package]`, the names on the left are the **aliases**
we chose for the input directories. To try a different version of the
dataset, change the version on the right. The trainer will still
find the files at `inputs/dataset`.

Only `start` is required under `[commands]`. The other two commands
let GDAC [interrupt and resume training](/gdac/book/preemption-and-recovery/).
In Project A, `checkpoint.py` asks the trainer to save its state and
exit, then waits for confirmation. The trainer's `--resume` option
restores that state, including the learning rate, from `outputs/latest.pt`.
For a program that can't resume, leave out both `interrupt` and `resume`.

## Submitting the two runs

With the packages registered, we can check which online nodes could
run the first experiment if they were idle.

```sh
gdac check train.toml
```

The check compares the resource requests with the hardware on each
node and looks up the input versions in the package catalog. A node
needs local copies of both packages by default. The check leaves the
queue alone, so you can change the file and check it again.

In our case, both nodes have the code and the dataset. We can submit
the first run even if every GPU is busy.

```sh
gdac submit train.toml
```

GDAC reads the [job file](/gdac/reference/job-file/) **at submission
time**. Once the first submission succeeds, we can edit `train.toml`
for the second run. Change the learning rate in `start` to `0.001`
and the name to `train-high-lr`. The two jobs need distinct names
while they're both open.

```sh
gdac submit train.toml
gdac jobs -a
```

Even if both jobs are still queued, `train-low-lr` will run with
`0.0001` and `train-high-lr` with `0.001`. Each submission returns a
different job ID. Each job has its own history and outputs.

So far we've taken the two entries in the package catalog for
granted. In [Working with Packages](/gdac/book/working-with-packages/)
you can register a directory of your own and make a copy available on
another node.
