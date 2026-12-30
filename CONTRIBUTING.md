# Working on GDAC

If you suspect a security issue, [report it privately](SECURITY.md).
Keep the details and any proposed fix out of public issues and pull requests.

- Default to English in the UI, including the CLI, TUI, help text, and errors.
  Keep user-supplied names, paths, and command output intact.
- Use `feat: <short summary>` for commit subjects, for example
  `feat: plan gpu allocations`.
- When a feature branch is needed, use `feature/<lowercase-kebab-case>`,
  for example `feature/plan-gpu-allocations`.

Start with the [design overview](docs/design/DESIGN.md) and the
[acceptance scenarios](docs/design/DESIGN_REVIEW.md#验收计划).
Keep design proposals and reviews in [the design directory](docs/design/README.md)
and add them to its index.
Include a regression test when implementing or changing a scheduling rule.

## User documentation

See the [documentation guide](website/README.md) to preview the English
site, add a page and test the examples. Keep runnable inputs in
[examples](examples/) so the book and the tests use the same files.
