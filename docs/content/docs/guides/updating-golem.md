+++
title = "Updating golem and your repository"
description = "Update gol itself, then the files it generated in your repository, and review what changed."
icon = "system_update"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 180
+++

**What you end up with:** the newest `gol` on your machine, and a repository whose generated files match it.

These are two separate updates. Do them in this order, because the second one compares your files with what
the installed `gol` would write.

| Command | Changes |
|---------|---------|
| `gol update` | The `gol` program on your machine |
| `gol update workspace` | The files in this repository that Golem generated |

## What you need first

- The [GitHub CLI](https://cli.github.com) `gh`, 2.66.0 or later, logged in. Golem uses it to download a
  release and [verify it](../../cli-reference/update/#integrity-verification).
- A repository with nothing uncommitted, so that the diff in step 3 shows only the update.

## 1. Update `gol`

```bash
gol update
```

```text
Updating golem from 1.18.2 to 1.19.1...
Update complete. Re-launching with updated binary...

Release notes for 1.19.1:
## What's Changed

- docs: say the go line is never lowered and drop the home page (#57)
- fix(generators): stop generating the hidden docs home page
- chore: bump version to 1.19.1
- fix(generators): never lower the go line of docs/go.mod
```

When there is nothing newer it prints `Already up to date.` A new major version is never installed unless
[you ask for it](../../cli-reference/update/#crossing-a-major-version).

Then check that your tools are still new enough for it:

```bash
gol preflight
```

## 2. Update the repository

In the repository, run:

```bash
gol update workspace
```

In a terminal it shows each suggested change and asks whether to apply it. Without a terminal it only lists
them, as here, in a repository without a docs site to which a project was added:

```text
10 suggested workspace update(s) available — run `gol update workspace` to review:
  • .gitignore (modified)
  • docs/content/docs/_index.md (missing)
  • docs/content/docs/adrs/_index.md (missing)
  • docs/content/docs/configuration/_index.md (missing)
  • docs/content/docs/contributing/_index.md (missing)
  • docs/content/docs/getting-started/_index.md (missing)
  • docs/go.mod (missing)
  • docs/hugo.toml (missing)
  • mise.toml (missing)
  • taskfile.yml (modified)
10 suggested change(s) left as-is — re-run `gol update workspace` to review again.
```

`modified` is a file you have that differs. `missing` is a file Golem would add.

{{< callout type="warning" >}}
**`--yes` accepts everything, the `missing` files too.** In a repository without a docs site it creates one,
and [CI then tries to publish it](../setting-up-github-actions/#4-decide-about-docs). If you do not want
the site, review the changes in a terminal and decline those files.
{{< /callout >}}

A security or correctness fix is not a suggestion: Golem applies it
[without asking](../../cli-reference/update/#gol-update-workspace) and names the file. That is one more reason
to start with nothing uncommitted.

## 3. Review and commit

```bash
git diff
```

```diff
   build-projects:
-    # golem:generated build-projects 1 sha256:ea229028ae75@1.18.2
+    # golem:generated build-projects 1 sha256:b1e89453fbb4@1.19.1
     desc: Build all projects
     deps:
       - build-hello
+      - build-worker
     # golem:generated-end build-projects
```

Most lines only change the version in a marker. Look at the others, run `gol build`, and commit.

## 4. Check CI

Usually there is nothing to do: the generated `ci.yaml` uses the newest 1.x of `gol` and of the workflows on
every run. If you set `golem-version` to an exact version, raise it too, so that CI and your machine generate the
same files.

## Check it

```bash
gol version
gol update workspace
```

```text
1.19.1
Workspace is up to date — no changes needed.
```

{{< callout type="info" >}}
The output on this page is from an update of 1.18.2 to 1.19.1, run for this guide. The interactive review was
not run: its description comes from the reference.
{{< /callout >}}

## What goes wrong

| What you see | Why, and what to do |
|--------------|---------------------|
| `integrity verification failed` | Most often `gh` is too old. See [what to do when it fails](../../cli-reference/update/#integrity-verification) |
| `golem-managed section(s) could not be reconciled` | You changed a line inside a generated block. Restore it, take the task over, or take Golem's version: [the three ways](../../cli-reference/update/#what-happens-to-your-edits-inside-golemgenerated-markers) |
| The files you declined are suggested again | Golem does not record what you decline. The reminder that files are out of date does not stop a command |
| CI writes `CI detected — report-only` | `gol update workspace` changes nothing in CI. Run it on your machine and commit the result |
| `Golem 2.0.0 is available` | A new major version. Read its release notes before you [cross over](../../cli-reference/update/#crossing-a-major-version) |

## Reference

- [`gol update`](../../cli-reference/update/): both commands, with every flag
- [Auto-update](../../configuration/config-yaml/#auto-update-behavior): let `gol` update itself
- [`gol eject`](../../cli-reference/eject/): take a generated task over for good
