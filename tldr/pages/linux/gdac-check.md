# gdac check

> Check whether a job fits on an online node at idle capacity. No transfers, preparations or reservations occur.
> Exit codes are 0 for a match, 1 for no match and 2 for an invalid or inconclusive check.

- Check the job as written:

`gdac check {{path/to/job.toml}}`

- Consider packages that could be transferred:

`gdac check {{path/to/job.toml}} --auto-transfer`

- Inspect per-node reasons and possible input sources as JSON:

`gdac --json check {{path/to/job.toml}} --auto-transfer --details`

- Check a proposed publication from outputs/tokens (Alpha 3):

`gdac check {{path/to/job.toml}} --publish {{datasets/tokens@1.0.0}}={{tokens}}`

- Check an inline shell command without executing it (Alpha 4):

`gdac check --ram {{1GiB}} -- 'pwd > outputs/where.txt'`

- Check two named cards on one node (Alpha 4):

`gdac check @{{train}} --node-id {{desk}} --gpu-cards {{top}} {{bottom}}`

- Check a two-GPU request with a preferred model (Alpha 4):

`gdac check {{path/to/job.toml}} --vram {{12GiB}} --gpu-count {{2}} --prefer-gpu-model {{Y16}}`

- Check a job that must resume on its original GPUs (Beta 1):

`gdac check {{path/to/job.toml}} --gpu-same-as self`
