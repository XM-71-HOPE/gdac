# gdac logs

> Read raw output from a job command. Requires Operator or Admin access.

- Read the latest main command’s output:

`gdac logs {{job_id}}`

- Find command IDs from earlier attempts:

`gdac --json job {{job_id}}`

- Read a specific command from the job:

`gdac logs {{job_id}} {{command_id}}`

- Save the latest output to a local file, overwriting it if it exists:

`gdac logs {{job_id}} >{{path/to/output.log}}`
