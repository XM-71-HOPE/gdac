# gdac submit

> Queue a job from a file or local template. Keep the returned ID.
> A check does not carry its options over to submission.

- Submit a job as written:

`gdac submit {{path/to/job.toml}}`

- Use a template with a new job name:

`gdac submit @{{baseline}} --name {{trial-17}}`

- Allow eligible nodes to fetch missing packages automatically:

`gdac submit {{path/to/job.toml}} --auto-transfer`

- Wait for another job to succeed before starting:

`gdac submit {{path/to/evaluate.toml}} --require {{job_id}}:success`

- Wait for a job to close, including failure or cancellation:

`gdac submit {{path/to/report.toml}} --require {{job_id}}:closed`

- Request exclusive use of the selected GPUs:

`gdac submit {{path/to/job.toml}} --exclusive`

- Publish outputs/tokens under an exact version on success (Alpha 3):

`gdac submit {{path/to/tokenize.toml}} --publish {{datasets/tokens@1.0.0}}={{tokens}}`

- Use a unique request ID and keep it for retries of this exact request:

`gdac --request-id {{run-17}} submit {{path/to/job.toml}}`
