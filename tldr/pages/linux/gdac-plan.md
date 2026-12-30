# gdac plan

> Preview one scheduling round. No job commands run.

- Save the current scheduling inputs, overwriting the file if it exists:

`gdac snapshot >{{path/to/snapshot.json}}`

- Simulate a local snapshot offline:

`gdac plan {{path/to/snapshot.json}}`

- Read the snapshot from standard input:

`gdac plan - <{{path/to/snapshot.json}}`

- Preview decisions for the current network:

`gdac plan --live`

- Get the live decisions in JSON:

`gdac --json plan --live`
