---
title: From a Command to a Job
description: Write a training job with a GPU request, versioned inputs and a pair of commands for checkpointing and recovery.
---

Suppose the command you want to run is

```sh
python train.py --data /data/books --lr 0.0001
```

You can run it from your project directory because you've already
chosen a machine, changed into the right directory and put the books
where the trainer expects them. Which of those decisions would you
like to leave to GDAC?

You might be happy to use any GPU with 12 GiB to spare. You'd
probably be less happy to let the choice of GPU determine which
edition of the dataset you train on.

## Write down what has to stay the same

GDAC calls each machine a **node**. A **job** runs on a single
node, even if it uses several GPUs. A **job specification** gives
GDAC the command to run and enough information to choose a node.

Here's a possible [job file](/gdac/reference/job-file/), `train.toml`. It uses a project's own scripts and
packages and assumes Python and the training libraries are installed
on the node. For a runnable example with no training dependencies,
see [Your First Job](/gdac/your-first-job/).

```toml
name = "books-low-lr"

[requires]
ram = "24 GiB"

[requires.gpu]
vram = "12 GiB"

[requires.package]
code = { name = "projects/a", version = "0.7.1" }
books = { name = "datasets/books", version = "1.3.0" }

[commands]
start = "python inputs/code/train.py --data inputs/books --lr 0.0001"
interrupt = "python inputs/code/checkpoint.py"
resume = "python inputs/code/train.py --data inputs/books --resume"
```

The job needs 24 GiB of host memory and 12 GiB on one GPU. A node
with two 8 GiB cards can't meet that request. A node with a single
16 GiB card might, depending on its other commitments.

## Give the command a working directory

The two names under `[requires.package]` explain how the command
can work on different machines. GDAC makes the requested versions
available under those names in the job's working directory.

| Path the program uses | What the job finds there |
| --- | --- |
| `inputs/code/train.py` | The script in `projects/a` version 0.7.1 |
| `inputs/books` | The contents of `datasets/books` version 1.3.0 |
| `outputs/` | A writable directory shared by all attempts of this job |

The program still opens `inputs/books` if the books live in
`/mnt/ssd/books` on the server. The input directories are read-only.

You can register a directory in place with `gdac package link`.
If you intend to edit the files in place, use `gdac package import`
first to give GDAC a separate copy. Register both code and data.
You can [send a package](/gdac/reference/commands/#manage-packages)
to another node ahead of time with `gdac package transfer`.

## Decide whether training can give way

In this project, `checkpoint.py` asks the trainer to write a
checkpoint under `outputs/` and exit. It waits for confirmation.
The resume command loads that checkpoint. Your program determines
what to save and how to signal the trainer.

If you can't safely interrupt the program, leave out both
`interrupt` and `resume`. A job with just a `start` command is
perfectly useful. It can wait its turn and run to completion.

## Put the job in the queue

Once the packages are available, you can check the specification
and submit it while all the cards are busy.

```sh
gdac check train.toml
gdac submit train.toml
```

By default GDAC looks for a node that already has the packages.
To allow an otherwise idle node to fetch missing inputs, add
`--auto-transfer` to both commands. The check only considers the
available sources. The submission authorizes the transfer, subject
to the node and package settings.

You can press Enter now and leave the choice of *where* and *when*
to GDAC. Keep the job ID from the submission receipt. In
[Thinking in GDAC](/gdac/book/thinking-in-gdac/) we'll use it to
follow the job, even if it changes processes along the way.
