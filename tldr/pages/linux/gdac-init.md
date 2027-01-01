# gdac init

> Create a private network or prepare this machine to join an existing one.
> Keep the generated credentials and recovery code private.

- Create a local network with a simulated GPU (job commands still run):

`gdac init --virtual {{16GiB}}`

- Create a compute node at an address other machines can reach:

`gdac init --id {{desk}} --my-host {{desk.example.org}}`

- Create a voting host that runs no jobs:

`gdac init --id {{control}} --role voter --my-host {{control.example.org}}`

- Build a deployment from a topology file:

`gdac init --dir {{path/to/deployment}} --topology {{path/to/machines.json}}`

- Prepare to redeem an invitation without creating a separate network:

`gdac init --join --my-host {{lab.example.org}}`

- Check the local execution backend after creating or joining a network (Beta 1):

`gdac runtime setup native`

- Start the local daemon after creating or joining a network:

`gdac start`

- Stop the daemon without cancelling running jobs:

`gdac stop`
