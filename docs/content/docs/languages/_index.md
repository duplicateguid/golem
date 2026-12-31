+++
title = "Languages"
description = "What each kind of project needs and how Golem builds it."
icon = "translate"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 150
+++

Golem builds a project with the toolchain of its language. Each page below covers one of them.

| Language | Detected by | Must also have | Command |
|----------|-------------|----------------|---------|
| [Go](go/) | `go.mod` | For a binary, `package main` in the project directory, or `--build-package` | `gol build go [name]` |
| [Java](java/) | `pom.xml` | A step in the POM that copies the jar to `artifacts/`, or there is no output | `gol build java [name]` |
| [.NET](dotnet/) | `*.sln` or `*.csproj` (a `*.csproj` may be in a subdirectory) | One `.sln` in the project directory itself, and `build-config.yaml` with a `publish` or `pack` entry | `gol build dotnet [name]` |
| [Blood](blood/) (pre-alpha) | `package.blood` or `workspace.blood` | An `entry` field or `--entry`, for a program. A committed `package.lock`, for a dependency that Blood downloads | `gol build blood [name]` |
| [Python](python/) | `pyproject.toml` or `requirements.txt` | With `pyproject.toml`, a committed `uv.lock` or `poetry.lock` | `gol build python [name]` |
| [pnpm](pnpm/) | `pnpm-lock.yaml` or `package.json` | `package.json`, `pnpm-lock.yaml` (unless `--no-frozen-lockfile`), and the `build` and `test:coverage` scripts | `gol build pnpm [name]` |

## Detection order

Golem looks in the project directory and takes the first language that matches, in this order: Go, Java, .NET, Blood, Python, pnpm. pnpm comes last, so that a project in another language that embeds a built frontend keeps its own language.

## What all languages share

- **The repository needs a `version.yaml` in its root**, and you run `gol build` from there. Without the file, the build stops with `Not a golem-managed repository`. Write it yourself, as the [`version.yaml` reference](../configuration/version-yaml/) shows: `gol generate all` does not create it.
- **The `semver` plugin must be installed**, because Golem computes the version with it: `gol plugin install semver`. Without it, the build stops with `the semver plugin is not installed`.
- **The project directory must be writable.** Every build writes into it. The Python, pnpm and Blood containers run as your user. The Go, Java and .NET containers start as root and switch to the user who owns the project directory, so what they write belongs to that owner. A Go build also creates the project's `artifacts/` directory as your user.
- **Output** goes to `artifacts/` in the project directory, and Golem then puts it in `artifacts/projects/<name>/` in the repository (or in `--artifact-dir`).
- **Flags, images and arguments** common to every language are in the [`gol build` reference](../cli-reference/build/): the [build image registry](../cli-reference/build/#build-image-registry), the [flags](../cli-reference/build/#flags) and [`--env` and trailing `--`](../cli-reference/build/#pass-through-arguments-and---env).
