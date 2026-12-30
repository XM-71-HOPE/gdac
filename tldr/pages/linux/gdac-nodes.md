# gdac nodes

> List machines, capacity and availability. A ready machine can still be busy.

- List the nodes and their resources:

`gdac nodes`

- Show a compact list of workers:

`gdac nodes --role worker {{[-s|--short]}}`

- Find members that have lost contact:

`gdac nodes --presence offline`

- Find execution nodes that are online but lack a valid resource sample:

`gdac nodes --presence online --readiness unavailable`

- Count ready execution nodes:

`gdac nodes --readiness ready --shortstat`
