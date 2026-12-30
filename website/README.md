# GDAC documentation

The English site covers `v0.1.0-alpha.1` (`c5ff3fe`) and
`v0.1.0-alpha.2` (`1e646e3`). Entry storage starts with Alpha 2.
Keep introductory exercises usable with both builds. Clearly mark
development-only lessons and test them on a matching CLI and daemon. List commands added after
Alpha 2 in the [development section](src/content/docs/reference/commands.md#development-builds)
of the command reference and verify them against the development CLI.
The site lives on `main` and builds
independently of GDAC.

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
index. The project path is `/gdac/`. We leave the public origin unset until
publication, so the local build reports that it skipped the sitemap. Only
`dist/` is site output. Keep it, `.astro/` and `node_modules/` out of Git.

## Test the exercises

Run `npm run check` to build the site, compare the downloads with their
sources and exercise the documentation against the CLI. The offline tests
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
| CPU publication, link registration, limits and version selection (development) | `tests/workloads.mjs` | 34870–34872 |

Set `GDAC_TEST_PORT` to change the first port for single-node tests
or `GDAC_NETWORK_PORT` for the two-node test. Run them sequentially.
The npm scripts build the local binaries. Neither suite needs a physical
GPU or access to a personal network.

To test an extracted release instead, run the Node tests directly with
`GDAC_TEST_ROOT` set to the absolute directory containing `bin/` and
`examples/`. Review the executable source before running the tests.

```sh
GDAC_TEST_ROOT=/path/to/extracted-release node --test tests/*.test.mjs
GDAC_TEST_ROOT=/path/to/extracted-release node --test --test-concurrency=1 tests/first-job.mjs tests/books.mjs tests/network.mjs tests/handoff.mjs tests/workloads.mjs
```

When comparing builds, also set `GDAC_TEST_PROFILE=alpha` or
`GDAC_TEST_PROFILE=development` for the offline tests. This checks the
intended feature set even when `gdac --version` reports `devel`.
The two workload tests skip on alpha releases. Require both to pass
on the development build. The producer and consumer come directly
from `examples/tokenize.toml` and `examples/use-tokens.toml`.

The site imports `hello.toml`, `books.toml`, `counter.toml`, `placement.json` and `queue.json` from
the repository's `examples/` directory on `main`. The tutorial
writes the job to a temporary file. The Book passes each snapshot to
`gdac plan -` using a quoted here-document. Both alpha tags and the pilot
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
[the tldr page](../tldr/pages/linux/gdac.md) in place. The documentation
build serves those exact files and the root [license](../LICENSE) under
`/gdac/downloads/`. The quick reference reads the same tldr examples.
Use `tldr --render ../tldr/pages/linux/gdac.md` with tealdeer to inspect
the terminal version. None of these steps installs a skill or uploads a page.
