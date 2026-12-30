# gdac

> Schedule jobs across Linux machines.
> Try `tldr gdac submit`, `tldr gdac jobs` or `tldr gdac package` for more examples.
> Use `gdac help <command>` for all options.

- See what would run using a local snapshot, without a daemon:

`gdac plan {{path/to/snapshot.json}}`

- Check network capacity and recent activity:

`gdac status`

- Check whether a job could fit on an idle node:

`gdac check {{path/to/job.toml}}`

- Queue the job and keep its ID:

`gdac submit {{path/to/job.toml}}`

- Include closed jobs in the queue listing:

`gdac jobs {{[-a|--all]}}`

- Find out why a job is waiting:

`gdac job {{job_id}}`

- Read the output of the latest main command:

`gdac logs {{job_id}}`

- Copy the outputs into a new local directory:

`gdac job export {{job_id}} {{path/to/new_directory}}`
