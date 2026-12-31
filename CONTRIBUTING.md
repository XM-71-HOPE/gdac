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

## Prepare a release

Run `make release` in a clean Linux checkout of the exact release tag.
To rehearse a candidate, create the tag in a disposable local clone.
Use the same Go toolchain for both builds and record `go version`.
The target needs Bash, GNU tar, gzip, coreutils and the Go modules.
It never creates a tag or publishes files.

Find the Linux amd64 and arm64 archives, matching source archive and
`SHA256SUMS` in `bin/releases/<tag>/`. A second run refuses to replace
them. Check `sha256sum -c SHA256SUMS` in that directory, extract each
binary archive separately and check its own manifest. Compare `REVISION`
with the tagged commit and check both programs with `go version -m`.
Repeat in a second clean checkout and compare the archive digests.

Run the [documentation tests](website/README.md#test-the-exercises)
against the extracted binaries on each available architecture. Record
cross-builds separately from runtime tests. Distribute the source archive
and checksums alongside the two binary archives.
