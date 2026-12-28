# gdac

> Schedule GPU jobs on one or more Linux machines.
> Use `gdac help <command>` for full options.

- Preview a scheduling round from a local snapshot without starting a daemon:

`gdac plan {{path/to/snapshot.json}}`

- Inspect the current network and its available resources:

`gdac status`

- Check whether a job could fit on an idle node without submitting it:

`gdac check {{path/to/job.toml}}`

- Submit a job and keep the returned ID:

`gdac submit {{path/to/job.toml}}`

- Find a job even if it has already closed:

`gdac jobs {{[-a|--all]}}`

- Inspect a job and its attempts:

`gdac job {{job_id}}`

- Preview what would start, resume or wait on the live network:

`gdac plan --live`

- Copy the outputs into a new directory:

`gdac fetch {{job_id}} {{path/to/new_directory}}`
