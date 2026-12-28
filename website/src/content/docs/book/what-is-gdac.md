---
title: What Is GDAC?
description: Start with a script that waits for a free GPU. Work out how to share two cards, run a job on another machine and give interrupted work its place back.
---

The command `python train.py` says nothing about *where* or *when* to run
the script. In a terminal, you choose the machine by opening a shell on it
and the start time by pressing Enter.

But what if your GPU won't be free for another few hours? Do you have
to be there to press Enter?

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

Perhaps we could release the lock as soon as we've started Python.
That would let the inference job in. Unfortunately, it would also
let the second trainer in while the first was still starting up.
How long do we need to hold the lock?

Just long enough to let the other script know that we've claimed
12 GiB. We could keep a file next to the lock for this purpose.
While holding the lock, each script checks how much memory the
others have claimed and, if there's room, adds its own entry. Then
it can release the lock and start Python. When Python exits, the
script takes the lock again to remove its entry.

Even if the GPU still shows all 16 GiB free, the file says that
12 GiB are spoken for. A second training run has to wait, but the
inference job can go ahead.

## Then along comes a second card

Someday you finally decided that one GPU is just not enough. You bought a second GPU so you can work on both projects at
once. For a while you are happy. You can put the scripts aside. You run Project A
on GPU 0 and Project B on GPU 1.

Now you'd like to queue a second run of Project A. You could have
the script wait for GPU 0, of course. But if Project B finishes
first, you'll have an idle GPU and a script waiting for a GPU to
be idle, which sounds too wasteful, considering the second card is much more powerful than your first one.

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

Each entry in the list is called a **job**, as you decided in the script. That script itself managing
which jobs to run is then named a **scheduler**. It makes the two decisions
you used to make at the terminal. Now you can tell it *what* to run, and we might just forget about other questions like *when* and *where*.

## What if the other GPU is on another machine?

Until you realized that it's pretty unlikely that you own a B300 at your household.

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

## Which books did we train on?

Of course, you might already have picked a machine without
meaning to, just by the way you wrote the command.

Take a training program that reads a collection of books. On the
workstation you might run it like this.

```sh
python train.py --data /data/books
```

That works on the workstation. On the server the books are in
`/mnt/ssd/books`. We could arrange to make both directories
available to the trainer under the same name, say `inputs/books`.
Then we could put this in the queue.

```sh
python train.py --data inputs/books
```

How do we know the two directories contain the same books?

If you copied the directory yourself, you might be quite confident
that they do. But suppose there's also a small index in that
directory that tells the trainer which books to set aside for
validation. A change to that one file could give the two machines
different validation sets even if every book were identical.

Say you try two learning rates, one on each machine. If you get a
lower validation loss on the server, did you pick a better learning
rate or give the model an easier exam?

You could compare the index files. There's a catch if the trainer
reads the index once at startup. Even if the files agree today,
you still need to know which index each trainer read. It would
have been handy to record that alongside the learning rate.

For one file we could record a checksum. For a directory we could
make a list of files with a checksum for each one. Use paths
relative to the directory and we can check either copy against the
same list.

We could give the collection a name and a version, say
`datasets/books@1.3.0`. That's short enough to put in a training
log. We'll call the collection a **package**, the list of files
and checksums its **manifest**, and each local copy of that version
a **replica**.

A checksum can tell you that you've overwritten yesterday's index,
but it can't give you yesterday's index back. So when you change
the split, you might keep a copy of 1.3.0 and publish the new
version as 1.4.0. Now you can repeat the comparison on either
split by asking for the same version on both runs.

Do we have to pick an exact version for every job? If you're just
checking that the trainer can read the data, either version might
do. Why wait for a busy workstation with 1.4.0 if the server
already has 1.3.0 and a free GPU? You can specify a range of
versions and still find out exactly which one the job used.

## Didn't we already send those?

How much data would you send to the server if you changed one
line of `train.py`?

If you were doing it by hand, you'd copy the code and leave the
200 GiB of books alone. If we put the code and the books in one
package, though, we've just made a new version of a 200 GiB package.

There's a useful rule of thumb here. If you'd like to update two
things independently, give them separate packages. Then the
scheduler can check the requirements for a job one at a time.

| The job needs | Workstation | Server |
| --- | --- | --- |
| 12 GiB of GPU memory | Busy | Available |
| Training code 0.7.1 | Ready | Missing |
| Books 1.3.0 | Ready | Ready |

Between them the two machines have everything the job needs.
Neither can start it.

You could send the code to the server yourself. In this case you'd
probably be happy to let the scheduler arrange the transfer while
the server has nothing else to run. But what if the server had the
code and was missing the books? Would you be equally happy to let
a job start a 200 GiB transfer?

We could make automatic transfers an option you choose when you
submit a job. Even then, we can leave the GPU assignment open.
If a card on the workstation frees up while the books are on
their way to the server, training can start on the workstation.
The server will have the books for the next run.

## Who saves the checkpoint?

So far we've assumed you're willing to wait for a GPU to become
available. What if you aren't?

Go back to the single 16 GiB card. Project A is running and
Project B is waiting. You'd like to generate an image on the same
GPU. Generating it takes a minute. Project A has another eight
hours to go, and the two won't fit on the card together.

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

## Who gets the GPU back?

When the image is ready, we could put A back in the queue. But B
was already waiting. If the two have the same priority and we put
A at the back, a one-minute interruption could easily turn into an
eight-hour wait.

Why not put A at the front as soon as the image is ready?

It might already be too late. Suppose A needs 12 GiB and image
generation needs 8 GiB. While the image is being generated, the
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

And if you're comparing two training runs, could you have a job
wait for both? Could you let the evaluations use a smaller GPU
and leave the big one free for the next run?

And the list goes on forever…

It's 2 a.m. You're at your terminal after all.

You started with two projects and a small script to help them share
a GPU. Somewhere along the way, the script became a third project.

**GDAC is that third project.**
