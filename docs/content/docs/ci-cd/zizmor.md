+++
title = "Zizmor"
description = "Check the GitHub Actions workflows of a repository that calls Golem with Zizmor."
icon = "policy"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 440
+++

[Zizmor](https://docs.zizmor.sh/) is a static analyser for GitHub Actions. It
reads workflow and action files and reports security problems in them, such as an
action that is not pinned to a commit or a script that pastes in untrusted text.

## Use it in a repository that calls Golem

The reusable workflows do **not** run Zizmor on your repository, and
`gol generate` does not add it. Golem's check covers Golem's files only. To check
your own:

1. Copy [`.github/workflows/zizmor.yml`](https://github.com/duplicateguid/golem/blob/main/.github/workflows/zizmor.yml)
   from `duplicateguid/golem`. It depends on nothing else in Golem.
2. Add a `.github/zizmor.yml` that allows the `v1` tag for Golem:

   ```yaml
   rules:
     undocumented-permissions:
       disable: true
     anonymous-definition:
       disable: true
     # Golem's workflows and actions may follow the v1 tag. Everything else must
     # be pinned to a commit.
     unpinned-uses:
       config:
         policies:
           "duplicateguid/golem/*": ref-pin
           "*": hash-pin
   ```

   Without the `unpinned-uses` part, Zizmor reports the generated
   `golem-ci.yaml@v1` line as an error. The alternative is to pin Golem to a
   commit and move the pin yourself.
3. In the generated `ci.yaml`, add `permissions: {}` on its own line above
   `jobs:`. The `ci` job keeps its own `permissions:` block, so nothing changes
   when it runs. Without this line the pedantic persona reports
   `excessive-permissions`.

With those two changes the generated `ci.yaml` has no findings in Zizmor 1.33.1.

How Golem checks its own workflows, including how to run Zizmor locally, is in
[Zizmor on Golem](../../contributing/zizmor/).
