# GDAC Dispatches All Compute

GDAC schedules GPU jobs across Linux nodes. Development is in progress.
See [implementation status](DEVELOPMENT.md), [design](DESIGN.md) and
[contributing](CONTRIBUTING.md).

## Simulate a scheduling round

Build with Go 1.26 or newer, then run either example without a GPU. The simulation reads a
snapshot, prints a proposed plan and exits. It runs no commands, transfers no
files, and reserves no devices.

```sh
go build -o bin/gdac ./cmd/gdac
bin/gdac plan examples/recovery.json
bin/gdac plan --json examples/nested.json
```

In the first example, a 12 GiB training job can resume alongside a 4 GiB
inference job. A 16 GiB render must wait. In the second, try changing the
render priority from 6 to 5. The render can still outrank inference, but
training would gain an indirect wait for a job of equal priority.

The JSON input is a planner snapshot. Use bytes or integer quantities such as
`"12 GiB"`. Set `concurrent` to enable sharing and `backfill` to allow smaller
jobs past a busy queue head. The queue contains eligible jobs. Lower
`enqueue_seq` wins at equal priority. A missing `attempt` on an existing
allocation means it is waiting to resume. Set `held` to prevent an unresolved
claim from resuming or yielding. The snapshot carries resolved permissions
(`can_preempt`, `can_yield`), both false when omitted. Live job policy is
resolved before scheduling. Use `--json` for the full target graph and
attempt IDs. A simulated plan does not grant permission to start a process.
