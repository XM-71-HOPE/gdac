---
title: Follow a job with gdac tui
description: Open the terminal dashboard, find a completed job, read logs from a previous attempt and compare reservations with GPU usage.
prev: false
next: false
---

You closed the terminal last night. When you open the dashboard
this morning, the Jobs view is empty. Where did the job go?

On a client with Viewer access or higher, open the terminal dashboard.

```sh
gdac tui
```

The dashboard starts with **open** jobs. If you followed
[Your First Job](/gdac/your-first-job/), try this on the private
node before you stop it.

## Find last night's run

1. Press `1` for Jobs, then `a` to include closed jobs. If the
   greeting finished, it should appear now.
2. Press `/`, type part of a name, ID or description and press Enter.
   Check the ID if two runs have the same name.
3. Press `l` to inspect the selected job. Press `v` for JSON if
   you need the attempt IDs. The report can include command text.
4. Press Esc to return. Use `/`, Ctrl+U and Enter to clear the search.

In **Beta 1**, select **Reason** or **Description** with
uppercase `J` and `K` in job details. Press Space to read the full value.
Use `u` and `d` to scroll one line or PgUp and PgDn to turn pages. Press
Space again to fold the text. The same keys work in node details. Lowercase
`j` and `k` select a different job or node.

The **Auto-transfer** row in Beta 1 is the **Auto-copy** row in Alpha 4.
On a job it shows whether you allowed GDAC to fetch missing inputs.
On a node it shows whether that node accepts automatic transfers.
The package must allow them too.

In Beta 1, open node details and look under **Runtimes** for the last
check of Native, venv and Docker. If someone just installed uv, run
`gdac runtime check venv` in a shell on that node. The dashboard
will pick up the next node report. You can look up the command
with `:help runtime check` without leaving the dashboard.

Use Shift+Tab for the previous tab and Tab for the next. Alpha 3
also accepts uppercase `H` and `L`, respectively. From Jobs, press
`H` to wrap around to Templates and `L` to return.

To find only failures, open the filter with `f`. Use ↑ and ↓ to move
and ← and → to change a setting. Choose a closed time window and
the failed state. Enter applies the filter and Esc discards the
edit. Reset with `r` in the filter. These choices affect your view
alone. The 24-hour counts at the top still cover the whole network.

## Read the right log

With Operator or Admin access, select a job and press Enter. Choose
**View logs**. A resumed trainer opens on the main command of its
latest attempt. If the question is why the trainer stopped the
first time, use ← and → to find the earlier interrupt command.
Use the same controls to inspect an upload or failure hook.

| Key in the log viewer | Effect |
| --- | --- |
| ↑, ↓ or PgUp, PgDn | Move within the current chunk. |
| `[` or `]` | Read the previous or next 64 KiB. |
| `r` | Refresh the log. |
| Esc | Return to the menu. |

You can also read a specific command from the shell with
`gdac logs JOB_ID COMMAND_ID`.

## Compare the card with its reservations

Press `3` for Overview. On a wide terminal, `g` focuses GPUs,
`n` nodes and `a` allocations. Enter expands the focused panel.
Press Esc to restore it. On a narrow terminal scroll the stacked
sections. You can also start directly here with `gdac tui --overview`.

| Reading | Question it answers |
| --- | --- |
| Used | What did the hardware report, including activity outside GDAC? |
| Allocations | Which jobs have claims on this device, including jobs that gave way? |
| Plan peak | How much could the scheduler need, including proposed starts and recoveries? |
| Dispatch | Over the observed window of up to 60 seconds, what share of ready card time was assigned to running jobs? |

Two jobs sharing a card still count as one assigned card. A trainer
can keep its card assigned while reading a file. That time counts
toward Dispatch even if the GPU is doing no work. Simulated cards
have no hardware utilization sample.

## Ask the CLI from any view

Press `:`, type `plan --live` and press Enter. The command bar
understands GDAC commands, quotes and backslash escapes. Use a
separate shell for pipelines and variable expansion. Esc hides a
running command. Press `:` to bring it back. Hiding a command
doesn't cancel it.

In Alpha 4, try `:check --ram 1GiB -- 'pwd > outputs/where.txt'`.
This checks whether a node could run the job. It leaves the queue
unchanged. The command bar omits inline scripts from its history.

The same key can do quite different things in another view.
In Jobs, `p` and `r` request pause and resume. Pressing Enter on
a preemption switch in the action menu changes it immediately.
For inspection, stick with `l` and the read-only commands above.

A disconnected banner marks a previous snapshot. Wait for a fresh
report before acting. Press `q` from the main dashboard to leave
the daemon and jobs running.
