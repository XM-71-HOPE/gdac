# Working on GDAC

- Default to English in the UI, including the CLI, TUI, help text, and errors.
  Keep user-supplied names, paths, and command output intact.
- Use `feat: <short summary>` for commit subjects, for example
  `feat: plan gpu allocations`.
- When a feature branch is needed, use `feature/<lowercase-kebab-case>`,
  for example `feature/plan-gpu-allocations`.

Start with [the design](DESIGN.md) and the [acceptance scenarios](DESIGN_REVIEW.md#验收计划).
Include a regression test when implementing or changing a scheduling rule.
