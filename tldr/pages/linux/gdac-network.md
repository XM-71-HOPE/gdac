# gdac network

> Manage membership, invitations and client access.
> Keep invitation files private. A node's role and its client permissions are independent.

- List members, roles and permissions:

`gdac network list`

- Create a new private network on the first host:

`gdac network create --id {{desk}} --my-host {{desk.example.org}}`

- Create a private invitation for a Worker from an Admin client:

`gdac network invite --id {{lab}} --role worker --out {{path/to/lab.invite}}`

- Redeem the invitation on the Worker, then run gdac start there:

`gdac network join {{path/to/lab.invite}} --my-host {{lab.example.org}}`

- Give an existing client read access without changing its role:

`gdac network access {{book}} viewer`
