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

## Continuous integration

The [CI workflow](.github/workflows/ci.yml) runs on pull requests targeting
`main`, pushes to `main` and manual runs. It checks three things in parallel.

| Check | What it covers |
| --- | --- |
| Go | Formatting, module integrity, `go vet`, a build of both programs and the full test suite on Go 1.26. |
| Race | The same Go tests with the race detector on Go 1.27. |
| Docs | The site, downloads, CLI examples, Book exercises and an interactive terminal session on Go 1.27 and Node.js 26. |

To [reproduce the checks](DEVELOPMENT.md#reproduce-validation), use a
Linux machine with Bubblewrap, user namespaces, uv and system Python.
The integration tests start real processes on loopback with virtual GPU
budgets. A passing run gives no evidence about physical GPUs or a live
Docker engine.

After all three checks pass, the release repository can
[deploy the documentation](website/README.md#publish-to-github-pages)
from `main`. Pull requests only run the checks.

## User documentation

See the [documentation guide](website/README.md) to preview the English
site, add a page and test the examples. Keep runnable inputs in
[examples](examples/) so the book and the tests use the same files.
