# gdac submit

> Queue a job from a file, local template or inline shell command. Keep the returned ID.
> A check does not carry its options over to submission.

- Submit a job as written:

`gdac submit {{path/to/job.toml}}`

- Use a template with a new job name:

`gdac submit @{{baseline}} --name {{trial-17}}`

- Allow eligible nodes to fetch missing packages automatically:

`gdac submit {{path/to/job.toml}} --auto-transfer`

- Wait for another job to succeed and use its exact GPUs (Beta 1):

`gdac submit {{path/to/evaluate.toml}} --gpu-same-as {{job_id}} --require {{job_id}}:success`

- Save the job's working directory to a file and let GDAC name the job (Alpha 4):

`gdac submit --ram {{1GiB}} -- 'pwd > outputs/where.txt'`

- Request exclusive use of the selected GPUs:

`gdac submit {{path/to/job.toml}} --exclusive`

- Publish outputs/tokens under an exact version on success (Alpha 3):

`gdac submit {{path/to/tokenize.toml}} --publish {{datasets/tokens@1.0.0}}={{tokens}}`

- Use a unique request ID and keep it for retries of this exact request:

`gdac --request-id {{run-17}} submit {{path/to/job.toml}}`
