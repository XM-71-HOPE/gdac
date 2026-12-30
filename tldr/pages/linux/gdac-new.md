# gdac new

> Draft a job in an editor and review it before submission.
> Choose s to submit, e to edit again or q to discard the draft.

- Start a new draft:

`gdac new`

- Start from a TOML file:

`gdac new {{path/to/job.toml}}`

- Try a change without editing the saved template:

`gdac new @{{baseline}}`

- Copy the definition of a previous job (Operator or Admin):

`gdac new --from {{job_id}}`
