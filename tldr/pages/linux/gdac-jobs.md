# gdac jobs

> Find open or closed jobs. Use the ID to inspect a closed job.

- List open jobs:

`gdac jobs`

- Find a name, ID or description across the full history:

`gdac jobs {{[-a|--all]}} --search "{{seed 17}}"`

- List jobs that failed in the last day, by closure time:

`gdac jobs --state failed --since {{24h}} --sort closed`

- Show the ten most recently closed jobs:

`gdac jobs --closed --sort closed --order desc -n {{10}}`

- Show open jobs whose latest attempt ran on a specific node:

`gdac jobs --node {{lab}}`

- Show the highest priorities first:

`gdac jobs --sort priority --order desc`

- Get the closed job count for the last week:

`gdac jobs --since {{7d}} --shortstat`
