# GDAC tldr pages

Start with [gdac](pages/linux/gdac.md) or pick a task. These English pages
ship with GDAC. Labels such as Alpha 4 and Beta 1 show when an example
first works. Use a matching client and daemon across the network.

| Task | Pages |
| --- | --- |
| Start a network and see what's running | [init](pages/linux/gdac-init.md), [status](pages/linux/gdac-status.md), [tui](pages/linux/gdac-tui.md) |
| Prepare a job | [new](pages/linux/gdac-new.md), [template](pages/linux/gdac-template.md), [check](pages/linux/gdac-check.md), [submit](pages/linux/gdac-submit.md) |
| Follow the queue and collect results | [plan](pages/linux/gdac-plan.md), [jobs](pages/linux/gdac-jobs.md), [job](pages/linux/gdac-job.md), [logs](pages/linux/gdac-logs.md) |
| Manage machines and files | [nodes](pages/linux/gdac-nodes.md), [node](pages/linux/gdac-node.md), [network](pages/linux/gdac-network.md), [package](pages/linux/gdac-package.md) |

For example, `tldr gdac package` covers linking, copying and checking a
dataset. Use `gdac help package transfer` for the arguments of one action.

## Use with tealdeer

Preview a page from the repository root or the extracted directory.
For a DEB or RPM installation, start in `/usr/share/doc/gdac`.

```sh
tldr --render tldr/pages/linux/gdac-package.md
```

To look up commands by name, check **Custom pages dir** in `tldr --show-paths`.
The following Bash commands use the default Linux location in tealdeer 1.9.
If you configured a different directory, set `pages` to that path instead.
Existing files are skipped. Review your old copies before replacing them.

```bash
pages="${XDG_DATA_HOME:-$HOME/.local/share}/tealdeer/pages"
mkdir -p "$pages"
for file in tldr/pages/linux/gdac*.md; do
  name=$(basename "$file" .md)
  cp -n "$file" "$pages/$name.page.md"
done
```

If tealdeer reports a missing cache on first use, run `tldr --update` once
to download the community index. The GDAC pages come from the local copies.

```sh
tldr gdac
tldr gdac submit
tldr gdac package
```
