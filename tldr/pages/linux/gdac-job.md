# gdac job

> Inspect a job, control its execution or reuse its outputs.
> Use the ID after a job closes. Only Operators and Admins can control jobs and copy outputs.

- Inspect an open job by name, even if the name resembles an ID:

`gdac job @{{train}}`

- Match only an ID prefix, quoting the hash for the shell:

`gdac job '#{{8e66}}'`

- Read the state and attempts of a job by ID:

`gdac --json job {{job_id}}`

- Assign the highest priority to a job:

`gdac priority {{job_id}} max`

- Request a pause, then check the job to see when it actually stops:

`gdac pause {{job_id}}`

- Return a manually paused job to the queue:

`gdac resume {{job_id}}`

- Copy a metrics directory from the outputs (Alpha 3):

`gdac job export {{job_id}} {{path/to/new_directory}} --path {{metrics}}`

- Register outputs/tokens from a successful job as a package in place (Alpha 3):

`gdac job publish {{job_id}} {{tokens}} {{datasets/tokens@1.0.0}}`
