---
title: What Is GDAC?
description: Start with a script that waits for a free GPU. Work out how to share two cards, run a job on another machine and give interrupted work its place back.
---

The command `python train.py` says nothing about *where* or *when* to run
the script. In a terminal, you choose the machine by opening a shell on it
and the start time by pressing Enter.

The awkward part is that you often know what you want to run long
before you know when you can run it. If the GPU is busy, you can
leave the command sitting at the prompt and come back later to
press Enter. Later might be two in the morning.

Of course, you could set up a cron job to start training at 2 a.m.
But the current job might finish at midnight or still be running at two.

You could take the guesswork out of it with a small script. Say
`train.py` needs 12 GiB of GPU memory. Have the script check once a
minute until it finds 12 GiB free, then run `python train.py` and exit.
For a single experiment, that may be all you need.

## How do you know there's room?

The script works well enough that you start using it in a second
project. Both projects happen to need 12 GiB, so now you have two
copies of the script watching the same 16 GiB GPU.

When the current job finishes, the first script sees 16 GiB free and
starts Python. While Python is still importing libraries, the second
script can see the same 16 GiB free and start another training run.
By the time both trainers try to load their models, they've asked for
24 GiB between them.

One way to fix this is to have each script acquire the same lock before
starting Python and hold it until training ends. If you're happy to run
one job at a time, you can stop here.

The trouble with holding the lock for the whole run is that even a
small inference job has to wait. If it needs only 4 GiB, it could fit
alongside either training run.

We only need the lock for the few moments it takes to decide who
gets the memory. Keep a file next to the lock with one entry for each
running program. Under the lock, a script checks the existing claims
and, if there's room, writes down its own. It can release the lock
before it even starts Python. When Python exits, the script takes
the lock again to remove its entry.

Even if the GPU still shows all 16 GiB free, the file says that
12 GiB are spoken for. A second training run has to wait, but the
inference job can go ahead.

## Then along comes a second card

Eventually you buy a second GPU. For a while you can put the scripts
aside. Project A runs on GPU 0, Project B on GPU 1, and you get to
work on both at once.

You have another run of Project A lined up. The old script can
wait for GPU 0, but Project B might finish first. Then you'll have
an idle GPU and a script waiting for a GPU to be idle. To make matters
worse, the idle card is the faster one.

You'd be happy to run the experiment on *either* card. If you
already have a script watching each card, you might be tempted to
give them both the command and let the first one to find room run
it. What stops the other one from running it too? The two scripts
can each acquire a lock because they're locking different cards.

On one GPU, you had to keep two experiments from claiming the same
card. Now you also have to keep two cards from claiming the same
experiment.

So far we've only made an entry in the file when a program was
about to start. What if we made one as soon as we decided to run it?

| Experiment | GPU memory | Assigned to |
| --- | ---: | --- |
| Project A, first run | 12 GiB | GPU 0 |
| Project B, first run | 12 GiB | GPU 1 |
| Project A, second run | 12 GiB | |

The empty cell is useful. It tells us there's work waiting for a
GPU, and it leaves us free to choose either card.

One program can look after this list for both cards. If GPU 1
becomes available first, the program writes “GPU 1” in the empty
cell and starts the experiment there. When GPU 0 becomes available,
it can see that the experiment already has a card.

Each entry in this list is a **job**. The program looking after the
list is a **scheduler**. It makes the two decisions you used to make
at the terminal. You can put the command in the queue as soon as you
know what to run, and leave *where* and *when* open.

## What if the other GPU is on another machine?

Buying another card worked out well. Buying a B300 for the occasional
experiment is a little harder to justify.

Suppose you rent a Linux server with a GPU of its own. You could
install a copy of the scheduler on it. But now you have two queues.
Which one do you put the second run of Project A in?

You'd like to put it in whichever queue will get to it first.
Predicting that is about as easy as picking a time for the cron
job. And putting it in both queues brings back the possibility
of running it twice.

We could give the server access to the same queue as the workstation.
All we'd have to change in the table is the way we name a GPU.
The last cell might end up saying `workstation/GPU 1` or
`server/GPU 0`. Either way, we only have to fill it in once.

In fact, you could have put the second run of Project A in the
queue *before you even thought of renting a server*. If it's still
waiting when the server joins, the scheduler can consider the new
GPU for it too.

## How does the dataset get there?

Suppose this is the command waiting in the queue when the server
joins the network.

```sh
python train.py --data /data/project-a
```

You've installed Project A's trainer on the server. The 200 GiB
dataset it needs is still on the workstation.

You could copy `/data/project-a` to `/mnt/ssd/project-a` on the
server. You'd also have to change the command in the queue. And if
a GPU on the workstation happened to free up first, you'd have to
change it back.

It would be convenient to tell the scheduler which dataset to use
and let each machine look up the path for itself.

Let's give the dataset a name, `datasets/project-a`, and keep a list
of machines that have a copy. We'll call the collection of files a
**package** and each copy a **replica**. You can put the workstation
on the list by registering the directory right where it is.

Now you can [ask for a copy on the server](/gdac/book/working-with-packages/#send-a-copy-to-another-node).
You only have to say which package you want and where you want it.
The scheduler can look up `datasets/project-a` and find the workstation.
The two machines transfer the files directly. Once the transfer
finishes, the server goes on the list too. The next dozen jobs on
the server can use that copy. If you rent a third machine, the
server can even supply the files.

That leaves the path. In the job we can ask for `datasets/project-a`
and give it a local name, `dataset`. Whichever machine gets the job
makes its own copy available at `inputs/dataset`.

```sh
python train.py --data inputs/dataset
```

You can put that job in the queue while the workstation is still
the only machine on the list. When a new replica becomes available,
the job you already submitted can use it.

## Which dataset did we train on?

Suppose you sent the dataset to the server last night. This morning
you correct a mistake in `validation.txt`, the file that lists which
samples to set aside for validation. You save it on the workstation.
Both machines still have the same samples, but they now use
different validation sets.

Now you try two learning rates, one on each machine. If you get a
lower validation loss on the server, did you pick a better learning
rate or give the model an easier exam?

You could compare the two copies of `validation.txt`. But if the
trainer reads the file once at startup, what you need to know is
which copy it read *then*. It would have been handy to record that
alongside the learning rate.

We already had to decide which files to send to the server. If we
kept that list and recorded a checksum for each file, we could also
check what arrived. We'll call that list a **manifest**. Using paths
relative to the package directory lets us check either copy against
the same manifest.

Give the package a version, say `1.3.0`, and associate it with the
manifest. Now we can put `datasets/project-a@1.3.0` in a transfer
request, a job file and a training log. All three refer to exactly
the same files, right down to `validation.txt`.

A checksum can tell you that you've overwritten yesterday's file,
but it can't give you yesterday's file back. So when you change
the split, you might keep a copy of 1.3.0 and register the new
version as 1.4.0. Now you can repeat the comparison on either
split by asking for the same version on both runs.

Do we have to pick an exact version for every job? If you're just
checking that the trainer can read the data, either version might
do. Why wait for a busy workstation with 1.4.0 if the server
already has 1.3.0 and a free GPU? You can specify a range of
versions and still find out exactly which one the job used.

## Auto-transferring data

Now you fix a typo in `train.py`. The server already has the
dataset, so you'd usually copy just the script. If we put the
code and the dataset in one package, though, we've made a new
version of a 200 GiB package.

There's a useful rule of thumb here. If you'd like to update two
things independently, give them separate packages. Then the
scheduler can check the requirements for a job one at a time.

| The job needs | Workstation | Server |
| --- | --- | --- |
| 12 GiB of GPU memory | Busy | Available |
| Training code 0.7.1 | Ready | Missing |
| Dataset 1.3.0 | Ready | Ready |

Between them the two machines have everything the job needs.
Neither can start it.

You could send the code to the server yourself. In this case you'd
probably be happy to let the scheduler arrange the transfer while
the server has nothing else to run. But what if the server had the
code and was missing the dataset? Would you be equally happy to let
a job start a 200 GiB transfer?

We could make automatic transfers an option you choose when you
submit a job. Even then, we can leave the GPU assignment open.
If a card on the workstation frees up while the transfer is in
progress, training can start on the workstation. The server will
have the dataset for the next run.

## One minute, just one minute.

Go back to the days when you had just one card. Project A is
running, Project B is waiting and you'd like to generate an image.
Generating the image takes a minute. A has another eight hours to
go, and the two won't fit on the card together.

You could put the image generation job ahead of B in the queue.
That would make it the first job to start eight hours from now.

If you were doing this by hand, you might ask A to save a
checkpoint and exit, generate the image, then resume A from the
checkpoint. Could the scheduler do that for you?

It knows how much memory each job needs, so it can work out whether
stopping the trainer would help. It can also check whether there's
another GPU you could use without interrupting anything. What it
can't tell from `python train.py` is how to save your work.

One trainer might save a checkpoint when it receives a signal.
Another might expect a request over a local socket. You know how
to stop your program safely, so you can supply two more commands
when you submit the job.

The `interrupt` command asks the trainer to save its progress and
waits for confirmation. The `resume` command picks up where the
trainer left off. If your program can't resume, you can leave
both out and the scheduler will let it run to completion.

We can now let a higher-priority job interrupt a lower-priority
one. This is called **preemption**. Both jobs have a say in it.
You can allow image generation to interrupt other work and still
protect a particular training run.

Even with permission, the scheduler has to wait for the interrupt
command to succeed *and* for the trainer to exit. Writing a
checkpoint can take quite a while, and a trainer that's finished
writing may still have the whole model on the GPU.

## Return to the Sender

When the image is ready, we could put A back in the queue. But B
was already waiting. If the two have the same priority and we put
A at the back, a one-minute interruption could easily turn into an
eight-hour wait.

Why not put A at the front as soon as the image is ready?

It might already be too late. Suppose A needs 12 GiB and image
generation needs 8 GiB. While the image is being generated, the 16 GiB
card has 8 GiB free. If the scheduler lets an ordinary 8 GiB job
start on the strength of that reading, and it's still running a
minute later, A can be first in the queue and still be 4 GiB short.

What if we left A's 12 GiB entry in the file when it stopped?
We know A and the job that interrupted it won't run at the same
time. We can let image generation use 8 GiB of that space for a
minute and still keep A's place on the card.

That leaves 4 GiB we can offer to other jobs without delaying
A's return. With sharing enabled, a 4 GiB inference job at the
front of the queue could start during that minute and run all
afternoon. As soon as the image is ready, there's room to resume A
alongside it.

Suppose you'd also like to evaluate the model when A finishes.
Normally you might wait for the training process to exit. In our
example it did that a minute ago, and A still has eight hours
of training left.

This is where it helps to distinguish a **job** from a **process**.
By the time you have your image, the original training process has
exited and a new one can pick up from the checkpoint. Both belong
to the same job, A.

So we can ask the scheduler to run the evaluation when *A succeeds*.
We can put both jobs in the queue before training even starts. A
can stop and resume several times and the instruction still makes
sense.

## Something that Dispatches All Compute

......

And if you're comparing two training runs, could you have a job
wait for both? Maybe yes, so you can add more `requirements` on the
status of different jobs. You added that to your scheduler program.

Could you let the evaluations use a smaller GPU
and leave the big one free for the next run?
Of course you could, so you decided that jobs should
have preferences and requirements on specific hardware.
So you put that into the program as well.

......

It's 2 a.m. You're still at your terminal after all.

You started with two projects and a small script to help them share
a GPU. Somewhere along the way, the script became a third project.

**GDAC is that third project.**

## A note on other schedulers

GDAC is one of several open-source schedulers you can use to share GPUs.
We designed it for personal workstations and small clusters where a few
people manage the queue together. On a single workstation, the same
daemon schedules and runs your jobs.

In this chapter, Project A could run on *either* the workstation or
the rented server. GDAC can choose between them because each run fits
on one machine. If a run needs GPUs on *both* machines at once, GDAC
can't schedule it.

For large clusters or distributed training across machines, we recommend
you check out [Slurm](https://slurm.schedmd.com/overview.html) or
[Kubernetes](https://kubernetes.io/docs/concepts/overview/) with
[Volcano](https://volcano.sh/docs/scheduler/plugins/gang/).

Slurm can allocate several nodes to one job. On Kubernetes, Volcano
can schedule the workers of a distributed training run as a group.
[Kueue](https://kueue.sigs.k8s.io/docs/concepts/cluster_queue/) is
another Kubernetes project that lets you set GPU quotas for different
teams.
