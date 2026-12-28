---
title: Reuse a job
description: Save a local template or edit a copy of an old job without changing the original. Know when to submit and when to resume.
prev: false
next: false
---

You want to try a different learning rate tomorrow. Save the job
definition today, while the run is still easy to find.

| What you want | What to use |
| --- | --- |
| Continue a paused run with its own checkpoints | `gdac resume JOB_ID` |
| Change a parameter for one new run | `gdac new --from JOB_ID` |
| Save a starting point for several new runs | `gdac template save JOB_ID baseline` |

Only the first choice keeps the same job and outputs. Repeating a job
doesn't copy its model weights. Make those available as an input if
the next run needs them.

## Keep the original definition

From an Operator or Admin client, replace `JOB_ID` with the full ID.
Choose an unused template name.

```sh
gdac template save JOB_ID baseline
gdac template show baseline
```

The template is local to this client. Review the commands and the
current priority. Pay particular attention to resolved dependency
IDs. A saved condition might still point to last week's training run.

To change the saved settings for one series of experiments, copy
the template and edit the copy.

```sh
gdac template copy baseline low-lr
gdac template edit low-lr
gdac template show low-lr
```

The editor runs on the client host. GDAC tries `GDAC_EDITOR`,
`VISUAL`, `EDITOR`, then `vi`. Use a wait option for a graphical
editor. In an SSH session the host running GDAC needs the editor.
Saving a template leaves the queue untouched.

## Change a single run

Use `gdac new @low-lr` for a private draft. Edit the name and command,
save and leave the editor. Check the parsed preview before choosing
`s` to submit, `e` to edit again or `q` to discard at the CLI prompt.
The draft leaves the saved template intact.

For a name change alone, you can skip the editor. The first command
below checks idle fit. **The second submits a new job.** Run it only
if you want the saved settings and have reviewed the check.

```sh
gdac check @low-lr --name trial-17
gdac submit @low-lr --name trial-17
```

Keep the job ID. Later changes to the template won't change the
job in the queue. If you lose the receipt, look for the run with
`gdac jobs -a --search trial-17` before considering another submission.

## Make the same edit in the dashboard

Open Templates with `4`. Pressing `e` here edits the **saved
template**. Pressing Enter first opens a **job preview**. Now `e`
edits only that draft. Esc discards the draft, and `s` submits it.

If you switch machines and find an empty Templates view, check
which client directory you opened. Joining the same network gives
you access to shared jobs. It leaves templates on their original client.
