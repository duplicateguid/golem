+++
title = "Guides"
description = "How to get a task done with Golem, step by step."
icon = "map"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 170
+++

A guide takes you through one task. For every flag and setting, use the
[CLI reference](../cli-reference/) and [Configuration](../configuration/). New to Golem? Start with the
[Quickstart](../getting-started/quickstart/).

## Pages

- [Put a project into an image](project-into-image/): copy what a project builds into a container image,
  and keep the copy out of git
- [Add a project or image](add-project-or-image/): to a repository that already has a taskfile
- [Change a build step](change-a-build-step/): change how a project is built, or replace a step of
  `gol build`
- [Scan for vulnerabilities](scan-for-vulnerabilities/): scan, read the findings, and fix or ignore one
- [Setting up GitHub Actions](setting-up-github-actions/): from a repository that builds on your machine to
  a pipeline that publishes its images and charts
- [Making a release](making-a-release/): publish the version in `version.yaml`, and start the next one
- [Deploying to a cluster](deploying-to-a-cluster/): install your image and its Helm chart, first on your
  own machine
- [Updating golem and your repository](updating-golem/): update `gol`, then the files it generated
- [Helm test profiles](helm-test-profiles/): lay out QA scenarios as override profiles, deploy one
  with `--profile`, and run your tests
- [Migrating Helm tests to profiles with AI](migrating-helm-tests-to-profiles/): a copy-paste prompt
  that lets an AI assistant move an existing Helm test setup to profiles
