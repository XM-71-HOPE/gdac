# GDAC repository guide

GDAC Dispatches All Compute. This is a Go project for scheduling jobs across
Linux machines. Use English by default in the CLI, TUI, help, prompts, and
diagnostics. Preserve user-provided names, paths, and program output. The
design documents and maintainer discussions are primarily in Chinese.

## Repository conventions

- Use commit subjects of the form `feat: <short summary>`.
- If a branch is needed, name it `feature/<lowercase-kebab-case>`.
- Keep commits local unless the user requests publishing. Stage the intended
  files explicitly. Do not commit credentials, node state, datasets or builds.
- Keep the code, examples, and test instructions in sync. Record verified
  progress in [DEVELOPMENT.md](DEVELOPMENT.md). Distinguish simulations from
  tests on live devices.

## Design sources

Keep design documents and reviews together in [docs/design](docs/design/README.md).
Update the index when adding or moving a document.

- Start with [DESIGN.md](docs/design/DESIGN.md).
  [ENGINEERING.md](docs/design/ENGINEERING.md) describes the proposed
  architecture. Check actual implementation status before relying on a
  proposed library or command.
- [TERMINAL.md](docs/design/TERMINAL.md) covers CLI reports, TUI layout,
  keyboard behavior, editor handoff and user-facing language.
- [SCHEDULER.md](docs/design/SCHEDULER.md) and
  [PREEMPTION.md](docs/design/PREEMPTION.md) specify placement, strict
  recovery, and accounting.
- [TASK_DEPENDENCIES.md](docs/design/TASK_DEPENDENCIES.md) covers events,
  concurrent intents, and hooks. [RUNTIME.md](docs/design/RUNTIME.md)
  covers execution evidence.
- [FILES_AND_ENVIRONMENT.md](docs/design/FILES_AND_ENVIRONMENT.md) specifies
  versions, transfer, cleanup, and environment isolation.
- Map behavior tests to the
  [acceptance scenarios](docs/design/DESIGN_REVIEW.md#验收计划).
  Earlier review proposals are historical where they conflict with confirmed
  behavior. Document material deviations.

## Critical invariants

- Scheduling is deterministic and side-effect free. A plan cannot authorize
  execution. Count each allocation in full. Check new *indirect* waits too.
- Only a majority of voting members (`compute` and `voter`) can approve new
  commands. Only trusted voters hold control store credentials. Entry and
  worker hosts are outside that trust boundary. Authorize client requests on
  voters. A valid start grant already received may be used once offline.
  Unknown execution retains its reservation until reconciled. Never blindly
  replay a command on restart. Users restart GDAC manually.
- Keep job closure, resource release, and hook results separate. Dry runs
  cannot execute commands, copy packages, or reserve resources.
- Treat paths, manifests, network inputs, and runtime metadata as untrusted.
  Never prune the last managed copy based only on a writable external link.

## Verification

Format changed Go files with `gofmt`. Run focused tests while developing,
then `go test ./...`, `go test -race ./...`, `go vet ./...`, and
`git diff --cached --check` before committing code. Use isolated temporary
directories, loopback ports and controlled test commands. Keep tests independent
of personal projects, active GPU workloads, and real cluster data.
