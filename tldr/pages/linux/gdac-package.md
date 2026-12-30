# gdac package

> Manage versioned datasets, code and environments.
> Paths belong to the target node. Use `--node` for a replica and `--to` for a transfer destination.

- List replicas and transfers across the network:

`gdac package list`

- Find approved source directories on a node (Alpha 3):

`gdac node roots list --node {{desk}}`

- Register an approved directory in place:

`gdac package link {{/data/books}} {{datasets/books@1.4.0}} --node {{desk}}`

- Copy files into managed storage when an independent copy is needed:

`gdac package import {{/data/images}} {{datasets/images@1.0.0}} --node {{desk}}`

- Request a copy on another node, letting GDAC choose the source:

`gdac package transfer {{datasets/books@1.4.0}} --to {{lab}}`

- Check replicas and transfer progress for that version:

`gdac package inspect {{datasets/books@1.4.0}}`

- Verify a Worker replica through its serving voter:

`gdac --via {{desk}} package verify {{datasets/books@1.4.0}} --node {{lab}}`

- Preview cleanup of automatic copies unused for a week:

`gdac package prune --node {{lab}} --auto --unused-for {{7d}}`
