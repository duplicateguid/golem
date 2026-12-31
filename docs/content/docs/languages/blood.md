+++
title = "Blood"
description = "Projects and workspaces, which compiler a build uses, packages and lock files."
icon = "bloodtype"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 140
+++

Check, test, lint and build a [Blood](https://github.com/anomalyco/blood) project inside the
`build-blood` container image.

{{< alert context="warning" >}}
Blood is **pre-alpha**, releases often and keeps no backward compatibility. CI builds use the
latest Blood release, so **they are not reproducible**: a build can break, or produce a different
result, with no change in your project. Local builds can use an older release than CI does.
{{< /alert >}}

## Projects, libraries and workspaces

A directory is a Blood project when it holds `package.blood` or `workspace.blood`. It is
**executable** when `package.blood` has an `entry` field or `--entry` is given, and otherwise a
**library**, which is not built. `--type` overrides the detection.

| Project | Default | `--skip-validation` | `--skip-lint` |
|---------|---------|---------------------|---------------|
| Executable | check, test, lint, build | build | check, test, build |
| Library | check, test, lint | check | check, test |

The steps run once at the project root and cover every member of a workspace. A workspace root
has no `entry`, so it counts as a library: pass `--entry`, such as `--entry app.main`, to build one
of its programs. `gol build projects` and the full pipeline pass no `--entry`. To build a workspace's
program with them, put `gol build blood <name> --entry <entry>` in a `build-<name>` task.
`gol build projects <name>` runs that task directly, but a build of all projects uses it only when a
`build-projects` task calls it, as the generated taskfile does.

A project with no tests passes with a warning.

## Output

The program is named after the project and written to the project's own `artifacts/` directory, as
is the JUnit report, `artifacts/test-results/TEST-results.xml`. A successful build copies both to
`artifacts/projects/<name>/`. A failed build copies nothing, so look for the report of a failed test
in the project's `artifacts/test-results/`. To build more than one program from a workspace, give
each its own `--artifact-dir`: building a second program into the same directory removes the first.

The program is an x86-64 Linux binary. It needs **glibc 2.34 or newer** (Debian 12, not Alpine)
and a CPU with **AVX2**; `--env BLOOD_CPU=generic` lifts the CPU limit.

Blood has no coverage tool and `blood build` takes no version, so Golem produces **no coverage**
and does **not stamp a version** into the program.

## Which Blood is used

**In CI** nothing is taken from the runner: every build downloads the latest release from GitHub,
or only the requested version with `BLOOD_VERSION`, so it needs network access. `--blood-dir` is
ignored.

**Outside CI**, the build uses your own Blood install. It is mounted into the container, not
copied. On an x86-64 Linux host, Golem takes the first complete install (`blood` with
`std-store/sysroot.k2` beside it) from:

1. `--blood-dir`: the directory holding `blood`, or an installer's root such as `~/.blood`. A
   directory without a complete install is an error: Golem does not fall back to another install.
   So is one that leads to a `blood` in a version directory other than the default of its install,
   such as `~/.blood/toolchains/v0.0.27`, or a `bin/blood` or `default` link to it, when
   `~/.blood/default` leads to another version: use `--env BLOOD_VERSION=X.Y.Z` for that.
   An empty value (`--blood-dir ""`) mounts nothing from the host.
2. `blood` on `PATH`, with symlinks resolved.
3. `~/.blood`.

A `blood` on `PATH` that lies in a non-default version directory of an install made by Blood's
installer is not an error: Golem mounts the whole install, and the build uses its default version,
not that one, unless `BLOOD_VERSION` or the project's `toolchain` pin names another.

If there is none, Golem creates `~/.blood` and the build installs Blood there. On other hosts, such
as a Mac, your own install cannot run in the container: without `--blood-dir` (which must then hold
an x86-64 Linux install), Golem uses a separate install in `golem/blood` in your user cache directory, with the same rules.

How an install is treated depends on how it was made:

| Install | Recognised by | Mounted | Updated |
|---------|---------------|---------|---------|
| By Blood's installer | the binary is in `<root>/toolchains/v<version>/` and `<root>/default` leads to a version directory directly inside the same `<root>/toolchains`, and `<root>` is not `/`, your home folder or a parent of it | the root, writable | yes, at most daily |
| By hand or a package manager | anything else | the binary's directory, read-only | no; used as it is, and once a day the build says when a newer release exists |

**Daily update.** A local build installs the latest release when no successful check for one is
recorded, as on the first build, or the last one is 24 hours old or more. The installer makes it the default, so `blood` in your terminal moves
with it. If the update fails, for example offline, the build warns and uses the installed version.

`--update-blood` checks now instead of waiting, and the build fails if it cannot. It cannot update
an install made by hand or by a package manager, and stops with an error for one.

**Fixing a version.** A project's `toolchain` pin in its manifest is honoured, and downloaded if
needed. `--env BLOOD_VERSION=X.Y.Z` uses that version for one build and overrides the pin. It
changes no default. With an install made by hand or by a package manager, a requested version, or
a pinned one that differs from the install, is downloaded inside the container on every build.

**Old versions.** Golem deletes none. When more than five are installed, the build says how many
and where. Remove the ones you no longer need by deleting their `toolchains/v<version>` directories,
keeping the default.

**Network.** CI builds need network access to GitHub. A local build needs it when Blood is not
installed yet, or for a version or package that is not downloaded yet; a failed update check only
warns. To build offline with `gol build blood`, also pass `--pull missing`: the default pull policy,
`always`, contacts the image registry.

## Packages and lock files

Outside CI, your folder of downloaded Blood packages is mounted too, writable, so a package
downloaded on the host or by a build is there for both. Golem takes it from `$BLOOD_PKG_CACHE`,
else `$BLOOD_CACHE_DIR/v1/pkgs`, else `$XDG_CACHE_HOME/blood/v1/pkgs`, else `~/.cache/blood/v1/pkgs`.

With a `package.lock`, the build fetches the packages before any other step. Blood's own packages
are locked to the compiler's release, so a new release makes the lock stale. The build then runs
`blood pkg update`, which may also move third-party packages, warns, and puts your original
`package.lock` back afterwards. Any other fetch failure fails the build.

{{< alert context="warning" >}}
An install made by Blood's installer and the package folder are mounted **writable**, so code a build
runs (your tests, for example) can change the compiler and packages you later use on the host. An
install made by hand or by a package manager is read-only, but the package folder is writable either
way. Golem never mounts `/`, your home folder (with symlinks resolved) or a parent of it writable as
an install: it mounts only the version directory, read-only, and does not update it.

`--blood-dir ""` mounts neither, and each build then downloads Blood and its packages again. The flag
exists only on `gol build blood`: locally, `gol build` and `gol build projects` mount the install and
the packages. For a project you do not trust, build it with `gol build blood <name> --blood-dir ""`.
{{< /alert >}}

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Blood project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project and program name (derived from positional name if not set). Letters, digits, `.`, `_` or `-`, with at least one letter or digit |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for builds |
| `--type` | string | *(auto-detected)* | `executable` or `library` |
| `--entry` | string | *(from `package.blood`)* | Entry point to build, such as `app.main`; ignored for `--type library` |
| `--update-blood` | bool | `false` | Install the latest Blood release now instead of waiting for the daily check |
| `--blood-dir` | string | *(found as above)* | Blood install to use; an empty value mounts nothing from the host |
| `--skip-lint` | bool | `false` | Run check and test but skip the lint step |
| `--pull-policy` / `--pull` | string | `always` | Docker pull policy (`always`, `missing`, `never`) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

Arguments after a trailing `--` are limited to three repeatable named channels: `--test-arg`
(`blood test`), `--lint-arg` (`blood lint`) and `--build-arg` (`blood build`). Anything else is an
error.

## Examples

```bash
gol build blood app
gol build blood app --update-blood
gol build blood app --blood-dir ""
gol build blood app --env BLOOD_VERSION=0.0.28
gol build blood app -- --test-arg -k --test-arg parser
```

### Build a Blood Project

```bash
gol build blood app
```

### Build One Program of a Blood Workspace

```bash
gol build blood tools --entry cli.main
```
