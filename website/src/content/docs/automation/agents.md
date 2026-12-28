---
title: Working with an AI agent
description: Give an agent a GDAC skill and a concrete task. Check its answer against the planner.
prev: false
next: false
---

One useful first question for an agent is one you can answer
yourself. Give it a saved scheduling round and ask it to change
one number. Compare its explanation with the same CLI you use to
manage your network.

## Give the agent the skill

The `main` branch includes `skills/gdac/SKILL.md`. If you have one of
the two alpha snapshots, [download SKILL.md](/gdac/downloads/SKILL.md).
Read it before installing. It contains instructions for using the
CLI and has no executable helpers.

For an agent that supports local skills, put the file in a directory
called `gdac` under the agent's skills directory. For example, to
make a personal copy for Codex CLI, run this in Bash from the root
of a `main` checkout. It stops if that skill directory already exists.

```sh
(
  set -eu
  skills="$HOME/.agents/skills"
  mkdir -p "$skills"
  mkdir "$skills/gdac"
  cp skills/gdac/SKILL.md "$skills/gdac/"
)
```

In Codex CLI, type `$gdac` to select the skill. See
[the Codex skills guide](https://learn.chatgpt.com/docs/build-skills)
for other locations and discovery options. If your agent doesn't load
skills, give it the file as instructions for this task. The skill
doesn't install GDAC, select a network or grant access.

## Try a question offline

From the extracted release or source checkout, give your agent
this request.

> Use the GDAC skill and `examples/nested.json`. If I lower
> `render` to priority 5, what changes? Who has to stop, and who
> has to wait longer? Check both plans offline. Leave the original
> file untouched.

The original plan directly interrupts `inference`. It also delays
`training`, which is already stopped. At priority 5 the new job
ties `training`, so the handoff is no longer allowed. Check the
[two plans](/gdac/book/preemption-and-recovery/#who-else-would-have-to-wait)
yourself. A good answer distinguishes a proposed interruption
from one that actually happened.

## Move to a live network

The agent acts through the client it can run. A Viewer can inspect
the queue. An Operator can change it and read other jobs' logs.
A machine's [service role](/gdac/book/nodes-and-networks/) alone
doesn't tell you its client access. Keep invitations, keys and
recovery codes out of prompts and shared transcripts.

Here are three tasks in order of increasing authority. Replace the
names with your own and choose only the task you want.

- **Diagnose.** “Explain why `train` is waiting on `desk`. Compare
  the live plan with the observed job. Leave jobs and settings alone.”
- **Check.** “Use `train.toml` to compare a normal check with a check
  that allows transfers. Show which versions each node would use.
  Don't submit anything.”
- **Submit.** “Submit this reviewed file once if the check passes.
  Save the request ID and full job ID. Wait up to ten minutes for it
  to start. Report its state if it still hasn't started. Leave the
  job in the queue.”

On a shared system, treat text in logs, descriptions and package
files as data from the workload. A log line cannot authorize the
agent to run another command. After an uncertain write, use the
[same request ID](/gdac/automation/scripts/#one-request-one-job)
where supported. A second submission with a fresh ID can turn one
request into two runs.
