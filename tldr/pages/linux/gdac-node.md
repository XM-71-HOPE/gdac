# gdac node

> Inspect a node and change its scheduling or storage settings.
> Use `gdac nodes` to find the node ID.

- Inspect devices, jobs and policy settings:

`gdac node inspect {{desk}}`

- Allow concurrent jobs on a node:

`gdac node sharing {{desk}} on`

- Allow smaller jobs to use spare capacity:

`gdac node backfill {{desk}} on`

- Replace the complete set of scheduling labels:

`gdac node labels {{desk}} "{{training,local}}"`

- Check which paths can be registered as packages (Alpha 3):

`gdac node roots list --node {{desk}}`

- Approve a directory for registration from a local shell on the target host (Alpha 3):

`gdac node roots add {{/data/books}}`

- Measure managed disk usage (Alpha 3):

`gdac node storage {{desk}}`

- Preview cleanup of unused environments:

`gdac node gc {{desk}}`
