# GDAC documentation

The English site covers [four alpha releases and the Beta 1 development build](src/content/docs/installation.md#check-the-revision).
Keep introductory exercises usable with all five builds. Entry storage starts
with Alpha 2. CPU-only jobs and publication start with Alpha 3.
Inline shell commands, resource flags and the daemon's offline version
report start with Alpha 4. Beta 1 adds GPU binding to the first confirmed
start, cgroup-aware host memory, expandable dashboard fields and
[local runtime setup](src/content/docs/guides/runtime-setup.md).
Mark the first release that supports each lesson and test it with a
matching CLI and daemon. See [commands added in Alpha 3](src/content/docs/reference/commands.md#added-in-alpha-3).

## Work locally

From this directory, use Node.js 22.23.4 or newer and npm 9.6.5 or newer.

```sh
npm ci
npm run dev
```

Follow the local URL under `/gdac/`. Use the development server for editing.
To check search, run the production build and preview it locally.

```sh
npm run build
npm run preview -- --host 127.0.0.1
```

The build validates internal links and headings and generates a Pagefind
index. Canonical URLs and the sitemap use `https://xm-71-hope.github.io/gdac/`
even in local builds. Only `dist/` is site output. Keep it, `.astro/` and
`node_modules/` out of Git.

## Publish to GitHub Pages

Publishing is off by default. Before the first deployment, check that the
release tag in [Installation](src/content/docs/installation.md#build-from-source)
is available on GitHub and points to the tested commit. Compare the two
IDs from the repository root.

```sh
git rev-parse 'refs/tags/v0.1.0-alpha.4^{commit}'
git ls-remote --exit-code origin 'refs/tags/v0.1.0-alpha.4^{}'
```

When the repository is public and the site is ready for readers, a
maintainer can enable [GitHub Pages with Actions](https://docs.github.com/en/pages/getting-started-with-github-pages/using-custom-workflows-with-github-pages).

1. In **Settings → Pages**, set **Source** to **GitHub Actions**.
2. In **Settings → Environments**, restrict the `github-pages` environment
   to deployments from the `main` branch.
3. In **Settings → Secrets and variables → Actions → Variables**, add
   the repository variable `GDAC_PAGES_ENABLED` with the value `true`.
4. In **Actions → CI**, choose **Run workflow** on `main`. Follow the
   deployment URL and check Installation, search and the skill download.

Each subsequent push to `main` runs the same [workflow](../.github/workflows/ci.yml).
The Docs job uploads `website/dist/` from its tested build. Deployment
waits for Go, Race and Docs to pass. Only the deployment job gets Pages
and OIDC write permissions. Private repositories, forks and pull requests
skip both upload and deployment. Removing the variable stops future
deployments. The existing site stays online until you unpublish it.

## Test the exercises

Run `npm run check` to build the site, check project paths and the sitemap,
compare downloads with their sources and exercise the CLI. The offline tests
check the command index, migration diagnostics, TOML examples, lifecycle
states and scheduling decisions. Template parsing uses a temporary client
directory. You need Linux, Make, Go 1.26 or later and `sed`.

Run `npm run test:loopback` separately for the following exercises.
Review the example files first. These tests start private daemons and run
real shell commands with simulated GPU capacity. They need Bubblewrap and
user namespaces. The Worker exercise uses Python 3 and the standard
`multiprocessing` module on Alpha 4 and later. Each test creates a fresh
deployment and shuts down its own daemons. Use `npm run test:first-job`
for the single-node submission examples.

| Exercise | Test | Default loopback ports |
| --- | --- | --- |
| Your First Job, single-script submission (Alpha 4) and the same GPUs across jobs (Beta 1) | `tests/first-job.mjs` | 29870–29872 |
| Working with Packages and using the job file reference's path variables after `cd` | `tests/dataset.mjs` | 31870–31872 |
| Add a worker, transfer a linked dataset and try a Python process pool | `tests/network.mjs` | 32870–32875 |
| Test a handoff and collect diagnostics after a child process fails | `tests/handoff.mjs` | 33870–33872 |
| CPU publication, link registration, limits and version selection (Alpha 3) | `tests/workloads.mjs` | 34870–34872 |

Set `GDAC_TEST_PORT` to change the first port for single-node tests
or `GDAC_NETWORK_PORT` for the two-node test. Run them sequentially.
The npm scripts build the local binaries. Neither suite needs a physical
GPU or access to a personal network.

On builds with `gdac runtime setup native`, the worker exercise checks
the default backend before starting the worker. It verifies that a
virtual Worker refuses a physical GPU grant and leaves both policy
files absent. The offline suite parses the CUDA job file without
executing it. Use the [restricted node guide](src/content/docs/guides/runtime-setup.md)
and the [training fixture](../integration/testdata/torch_gpu/README.md)
on a dedicated test machine with reserved IDs for physical acceptance.
Keep that test out of the default run.

The Alpha 4 script prints `/job`. Keep that check for the tagged release.
For portable examples, use `inputs/`, `outputs/` and `tmp/` in the initial
working directory. After changing directories, use `"$GDAC_INPUTS"`,
`"$GDAC_OUTPUTS"` and `"$GDAC_TMP"`. The dataset test runs both forms
and compares the exported files with the original validation split.

The loopback helper waits for the final attempt's release and for the
scheduler to remove the allocation. `tests/release.test.mjs` covers the
intermediate reports without relying on the timing of a live daemon.
The failure exercise expects exit 23, one `on_failure` command and a
diagnostic file in the exported directory.

To test an existing build, run the Node tests directly from this directory.
Set `GDAC_TEST_ROOT` to the absolute directory containing `bin/` and
`examples/`. Review the executable source first. Run the following in a
fresh shell so the overrides only apply to that session.

```sh
export GDAC_TEST_ROOT=/path/to/alpha-4
export GDAC_TEST_PROFILE=alpha.4
node --test tests/*.test.mjs
node --test --test-concurrency=1 tests/first-job.mjs tests/dataset.mjs tests/network.mjs tests/handoff.mjs tests/workloads.mjs
```

Use `alpha.1`, `alpha.2`, `alpha.3`, `alpha.4` or `beta.1` to check the feature set
and the clean client revision. For Alpha 3 and later, run these tests from
a clone containing the matching tag. The full revision must match the
tagged commit. Alpha 1 and Alpha 2 accept the tag and pilot revisions
listed in the installation guide. The two workload tests skip on Alpha 1
and Alpha 2. Both must pass on Alpha 3 and later. The single-script
exercise and the offline version comparison run on Alpha 4 and later.
The comparison job in the reference runs on Beta 1 and later. Its
loopback test uses the ID of a completed job and checks the recorded
node and GPU set.

For a build without Git metadata, `alpha` checks the older feature set
and `development` checks the current one. These two profiles skip the
revision check. The producer and consumer come directly
from `examples/tokenize.toml` and `examples/use-tokens.toml`.

For a release build, check out the tag before building both programs.
Run `go version -m bin/gdac bin/gdacd` from the source root. Check the
`mod` line for the tag and the build settings for the expected
`vcs.revision` and `vcs.modified=false`. A binary built before tagging
can have the same revision with a different module version.

The site imports `hello.toml`, `dataset.toml`, `counter.toml`, `placement.json` and `queue.json` from
the repository's `examples/` directory on `main`. The tutorial
writes the job to a temporary file. The Book passes each snapshot to
`gdac plan -` using a quoted here-document. Alpha 1, Alpha 2 and the pilot
archive predate these files, so keep the displayed shell blocks self-contained.

## Writing the GDAC Book

A reader should be able to **predict what GDAC will do next** without
knowing how the scheduler is implemented.

Keep the five parts in the [overview](src/content/docs/index.md) and
sidebar in the same order. Introduce package registration, transfer and
environment setup alongside the first job file. Use those examples to
explain the division of responsibility at the end of Thinking in GDAC.
Keep the scheduling rules in the main text so readers can skip the
mathematical appendix.

Assume the reader knows their own work and is new to GDAC. A familiar
command often gives you enough context to introduce an idea. For example,
the two paths in `python train.py --data /data/project-a` depend on where
the command runs. That gives the reader a reason to care about input
aliases before they see the TOML syntax.

Give each chapter room to take its own shape. A question is useful when
there are plausible competing answers. During preemption, the memory
that's free now and the memory GDAC can promise to another job really
can differ. Show why the difference matters. If a paragraph simply
explains what a command does, say it directly.

Once the reader has seen a rule at work, state the full rule somewhere
they can find again. For an ordered decision such as GPU placement,
include the tie breakers. Use the CLI's exact names for commands and
states. Link to the reference for the complete list of options and to
a guide for a procedure readers may want to follow separately.

Include an exercise when running it reveals something useful. Keep it
self-contained, with its own prerequisites and cleanup.

Distinguish offline planning, virtual capacity with real execution and
hardware tests. Make side effects clear before the command. Give examples
a fresh directory and a way out. Verify against the implementation, its
tests and `gdac help`. A design proposal alone cannot establish current behavior.

The diagrams in `src/assets/preemption/` are static SVGs with their
Mermaid source in the `metadata` element. The formulas use native MathML.
Check both in a browser after changing them. The scheduler's
`TestPeakAgainstAllReturnOrders` compares the maximum-flow calculation
with an independent enumeration of possible return orders.

## Add a page

Use Markdown under `src/content/docs/`. Choose MDX for a specific need,
such as importing the tested job file directly into `your-first-job.mdx`.
Set an English title and description. Add the page slug to the sidebar in
`astro.config.mjs` and link to it from a relevant page using
`/gdac/path/to/page/`. Never add empty sections to the live navigation.

| Section | Reader's goal |
| --- | --- |
| Getting Started | Build GDAC and collect a first result. |
| The GDAC Book | Learn a model that transfers to the next problem. |
| Guides | Complete one specific task. |
| Reference | Look up exact syntax, fields and behavior. |
| Automation | Use machine-readable interfaces, scripts and agents. |
| Development | Understand design decisions and contribute changes. |
| Transparency | Understand project-wide AI involvement and verification limits. |

Keep new runnable examples in [examples](../examples/) and test the same
files you show. Avoid executing arbitrary prose or shell blocks as tests.
Keep internal design and review documents in [docs/design](../docs/design/README.md).

## Maintain the downloads

Edit [the GDAC skill](../skills/gdac/SKILL.md),
[optional host instructions](../skills/host-policy.md) and
[the tldr pages](../tldr/README.md) in place. The site serves those files
and the root [license](../LICENSE) under `/gdac/downloads/`. The build
uses GNU tar and gzip to bundle the tldr pages with their installation guide.

Keep each tldr page focused on a command that benefits from several examples.
Group related actions such as `package link` and `package transfer` under
`gdac package`. Use a title like `# gdac package` and up to eight examples.
Preview a page with `tldr --render ../tldr/pages/linux/gdac-package.md`.
When adding a page, link it in the tldr guide and include its title in
[Quick reference](src/content/docs/reference/quick-reference.mdx). The
build discovers the Markdown downloads automatically. The checks compare the
archive and rendered examples with the sources and look up commands in
`gdac help` without running them.
