# GDAC documentation

The English site on `main` covers [three alpha releases](src/content/docs/installation.md#check-the-revision).
Keep introductory exercises usable with all three. Entry storage starts
with Alpha 2. CPU-only jobs and publication start with Alpha 3. Mark the
first release that supports each lesson and test it with a matching CLI
and daemon. See [commands added in Alpha 3](src/content/docs/reference/commands.md#added-in-alpha-3).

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
git rev-parse 'refs/tags/v0.1.0-alpha.3^{commit}'
git ls-remote --exit-code origin 'refs/tags/v0.1.0-alpha.3^{}'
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
user namespaces. Each test creates a fresh deployment and shuts down its
own daemons. You can still use `npm run test:first-job` for just the greeting.

| Exercise | Test | Default loopback ports |
| --- | --- | --- |
| Your First Job | `tests/first-job.mjs` | 29870–29872 |
| Packages and Replicas | `tests/books.mjs` | 31870–31872 |
| Add a worker | `tests/network.mjs` | 32870–32875 |
| Test a handoff | `tests/handoff.mjs` | 33870–33872 |
| CPU publication, link registration, limits and version selection (Alpha 3) | `tests/workloads.mjs` | 34870–34872 |

Set `GDAC_TEST_PORT` to change the first port for single-node tests
or `GDAC_NETWORK_PORT` for the two-node test. Run them sequentially.
The npm scripts build the local binaries. Neither suite needs a physical
GPU or access to a personal network.

To test an existing build, run the Node tests directly from this directory.
Set `GDAC_TEST_ROOT` to the absolute directory containing `bin/` and
`examples/`. Review the executable source first. Run the following in a
fresh shell so the overrides only apply to that session.

```sh
export GDAC_TEST_ROOT=/path/to/alpha-3
export GDAC_TEST_PROFILE=alpha.3
node --test tests/*.test.mjs
node --test --test-concurrency=1 tests/first-job.mjs tests/books.mjs tests/network.mjs tests/handoff.mjs tests/workloads.mjs
```

Use `alpha.1`, `alpha.2` or `alpha.3` to check the feature set and the
clean client revision. Run the Alpha 3 tests from a clone containing
the `v0.1.0-alpha.3` tag. They compare the full client revision with
the commit that tag names. Alpha 1 and Alpha 2 accept the tag and pilot
revisions listed in the installation guide. The two workload tests
skip on Alpha 1 and Alpha 2. Both must pass on Alpha 3.
For a build without Git metadata, `alpha` checks the older feature set
and `development` checks the current one. These two profiles skip the
revision check. The producer and consumer come directly
from `examples/tokenize.toml` and `examples/use-tokens.toml`.

For a release build, check out the tag before building both programs.
Run `go version -m bin/gdac bin/gdacd` from the source root. Check the
`mod` line for the tag and the build settings for the expected
`vcs.revision` and `vcs.modified=false`. A binary built before tagging
can have the same revision with a different module version.

The site imports `hello.toml`, `books.toml`, `counter.toml`, `placement.json` and `queue.json` from
the repository's `examples/` directory on `main`. The tutorial
writes the job to a temporary file. The Book passes each snapshot to
`gdac plan -` using a quoted here-document. Alpha 1, Alpha 2 and the pilot
archive predate these files, so keep the displayed shell blocks self-contained.

## Write for someone making a decision

A reader should be able to **predict what GDAC will do next** without
knowing how the scheduler is implemented.

1. Start with a decision the reader faces. Give them enough information
   to make a prediction before showing the result.
2. Introduce one distinction that explains it. For example, a job keeps
   its ID across attempts. Use the exact state and command names from the CLI.
3. After a worked example, give the full rule in one place. For a
   sequence of decisions, show what wins and when to move on to the
   next comparison. Link back to that section from related chapters.
4. Show how to check the result. Explain one plausible surprise, such as
   a job disappearing from the default list because it already finished.
5. Change one condition and let the reader apply the rule again. Each
   exercise should stand alone, with its own prerequisites and cleanup.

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
