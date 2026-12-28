---
title: Checking a scheduling rule
description: Trace an example from the Book to the offline planner and check a change against the same fixtures that readers use.
prev: false
next: false
---

A reader reports that a 5 GiB inference job waits even though the
training process is gone. Is that a bug? Start with a prediction
you can check. Training needs 12 GiB when it returns. On a 16 GiB
card, 4 GiB should fit alongside it and 5 GiB should have to wait
if inference can't preempt.

## Reproduce it offline

From the repository root, on Linux with Make and Go 1.26 or newer,
run

```sh
make build
bin/gdac --json plan examples/recovery.json
sed 's/"vram": "4 GiB"/"vram": "5 GiB"/' examples/recovery.json | bin/gdac --json plan -
```

Compare `dispatches`, `waiting` and `nodes.home.peak.vram`. With
4 GiB, the plan includes both jobs. With 5 GiB, only training
resumes. The waiting reason describes the proposed 17 GiB
combination. The **accepted** peak is only 12 GiB.

That difference is the useful part of a bug report. Save the input,
the revision from `bin/gdac --version`, the prediction and the
result. Reduce live snapshots to fictional data before sharing them.

## Find the rule

| If the question is… | Start here in the source tree |
| --- | --- |
| Which jobs enter the round? | `internal/control/schedule.go` |
| Which request gets a turn, and which earlier requests protect RAM? | `internal/scheduler/plan.go` |
| Which GPU sets qualify? | `internal/scheduler/match.go` |
| How do two placements compare? | `internal/scheduler/choices.go` |
| How is that result displayed? | `cmd/gdac/report_jobs.go` |

For a change to the planner, start with a small test in
`internal/scheduler`. Put it next to a similar case and refer to the
relevant acceptance scenario in `docs/design/DESIGN_REVIEW.md`.
For instance, T55 covers a recovery sharing the card with a smaller
request. Run that test alone, then the package.

```sh
go test -count=1 ./internal/scheduler -run '^TestRecoveryVersusQueuedJobT55$'
go test ./internal/scheduler
```

A planner test establishes what GDAC would propose. To show an
interrupt happened exactly once, you also need execution evidence
from a controlled run. Keep real workloads out of these tests.

## Check the published example

The `main` branch includes the site and its tests under `website/`.
From that directory, with Node.js 22.23.4 or newer and npm 9.6.5 or
newer, run

```sh
npm ci
npm run check
```

This builds the site, validates internal links and runs offline CLI
checks. The two commands from the example have counterparts in
`tests/planner.test.mjs`. If a rule changes, update the prediction,
fixture and test together. For changes to actual execution, see the
separate loopback tests in `website/README.md`.

Before committing Go changes, format the files you edited, run
`go test ./...`, `go test -race ./...` and `go vet ./...` from the
root, then check the staged changes with `git diff --cached --check`.
Record what ran and which hardware, if any, it used in `DEVELOPMENT.md`.

## License

GDAC is distributed under the [GNU Affero General Public License](/gdac/downloads/LICENSE.txt),
version 3 or any later version at your option (`AGPL-3.0-or-later`).
See [Transparency](/gdac/transparency/) for the project's use of AI
and the limits of the current validation.
