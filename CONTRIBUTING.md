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
Install `dpkg-deb`, `rpmbuild`, `rpm`, `rpm2cpio` and GNU cpio on the build
host. These are release tools. A normal `make build` only needs Go and Make.
The release target never creates a tag, installs a package or publishes files.

For a prerelease, use a tag such as `v0.1.0-alpha.4` or `v0.1.0-beta.1`.
Download filenames keep the hyphen. DEB and RPM metadata use
`0.1.0~beta.1-1` so an upgrade from Alpha 4 sorts before the final
`0.1.0-1`. During rehearsal, check both package managers' ordering.
Keep published download examples on the last available version until
the matching assets are live.

Find seven files and `SHA256SUMS` in `bin/releases/<tag>/`. Each of the
two Linux architectures gets a DEB, an RPM and a portable archive. The
source archive covers both. A second run refuses to replace the output.
The package build extracts each payload and checks both executables
against the portable build. Both package formats also include the
[release notes](RELEASE_NOTES.md) in `/usr/share/doc/gdac/`. Update the
notes for the candidate before tagging. The packages are unsigned and
have no service or deployment setup hooks.

Check `sha256sum -c SHA256SUMS` in the output directory, extract each
binary archive separately and check its own manifest. Compare `REVISION`
with the tagged commit and check both programs with `go version -m`.
Repeat in a second clean checkout with the same tools and compare the
digests. Exercise package installation and removal on disposable systems.
Check the paths, both version reports and an offline plan before removal.

Run the [documentation tests](website/README.md#test-the-exercises)
against the extracted binaries on each available architecture. Record
cross-builds separately from runtime tests. Distribute the source archive
and checksums alongside the archives and packages.

For the Unix CPU backend, rerun the [disposable VM tests](DEVELOPMENT.md#cpu-verification-and-replay)
with the verified x86-64 archive. Set `GDAC_REPLAY_BIN` to the absolute path
of its `bin/` directory so the guests use the packaged client and daemon.
Run the script from the matching source tree.

```sh
GDAC_REPLAY_BIN=/path/to/extracted/bin bash integration/testdata/unix_lab/replay.sh
```

Upload the files to a draft first. Compare each remote filename and
SHA256 digest with the local files before publishing. GitHub can rewrite
filenames during upload, which breaks checksums even when the bytes match.
