+++
title = "Blood"
description = "What a Blood project needs, which compiler a build uses, packages and lock files."
icon = "bloodtype"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 140
+++

{{< blood-banner >}}
**CI builds download the newest Blood compiler every time, on purpose.** Blood is pre-alpha and
changes almost daily, with no backward compatibility, so the build image holds no compiler.
**CI builds are not reproducible**: the same commit can pass today and fail tomorrow. Local builds
use your own install, which can be older. If Blood's installer made it, they update it once a day at
most; otherwise they never change it. This will change once Blood is stable.

To fix the version, set `toolchain` in the [manifest](#fixing-a-version), or pass
`--env BLOOD_VERSION=X.Y.Z` to `gol build blood`. With a `toolchain`, CI still downloads the newest
compiler first, but builds with yours.
{{< /blood-banner >}}

Check, test, lint and build a [Blood](https://github.com/anomalyco/blood) project inside the
`build-blood` container image.

## What your project needs

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| `package.blood` or `workspace.blood` in the project directory | Always | The directory is not a Blood project, and `gol build blood` fails |
| `entry` in `package.blood`, or `--entry` | You want a program | The project counts as a [library](#projects-libraries-and-workspaces): it is checked, tested and linted, but not built |
| `package.lock` | A package has a dependency that Blood downloads, such as one of Blood's own packages | `blood check` fails. Run `blood pkg lock` and commit the file |
| `toolchain` in the manifest | You want a [fixed compiler version](#fixing-a-version) | CI builds with the newest release, a local build with your installed one |
| Tests | Never | The build passes, with a warning |

Only the project directory is mounted into the container, so a dependency in a directory outside it
is not found. Put packages that use each other in one workspace and build the workspace.

### Projects, libraries and workspaces

A directory is a Blood project when it holds `package.blood` or `workspace.blood`. It is
**executable** when `package.blood` has an `entry` field or `--entry` is given, and otherwise a
**library**, which is not built. `--type` overrides the detection.

A workspace root has no `entry`, so it counts as a library: pass `--entry`, such as
`--entry app.main`, to build one of its programs. `gol build projects` and the full pipeline pass no
`--entry`. To build a workspace's program with them, put `gol build blood <name> --entry <entry>` in
a `build-<name>` task.
`gol build projects <name>` runs that task directly, but a build of all projects uses it only when a
`build-projects` task calls it, as the generated taskfile does.

## A minimal project

```
projects/hello/
├── main.blood
└── package.blood
```

`package.blood`:

```
Package {
    name: "app"
    version: "0.1.0"
    entry: "app.main"
}
```

`main.blood`:

```
namespace app

pub fn greet() -> str {
    "hello from app\n"
}

pub fn main() needs { std.sys.Stdio } fails { std.sys.IoError } {
    std.sys.Stdio.write_out(greet())?
}

test "greets" {
    assert greet() == "hello from app\n"
}
```

`gol build blood hello` then writes the program to `artifacts/projects/hello/hello`. This project
was built with Blood 0.0.28; a later release may need changes to it.

## What the build does

1. Chooses the compiler, and downloads it if needed: see [Which Blood is used](#which-blood-is-used).
2. Fetches the packages, if there is a `package.lock`.
3. Runs `blood check`, `blood test`, `blood lint` and `blood build`, in that order. The first one that
   fails ends the build.

| Project | Default | `--skip-validation` | `--skip-lint` |
|---------|---------|---------------------|---------------|
| Executable | check, test, lint, build | build | check, test, build |
| Library | check, test, lint | check | check, test |

Each step runs once at the project root and covers every member of a workspace, except the build,
which makes one program.

## What the build changes in your project

- **`artifacts/`** in the project directory receives the program and the test report. Add `artifacts/`
  to `.gitignore`; `gol generate all` does that.
- **`package.lock`** can change while the build runs, and is put back at the end: see
  [Packages and lock files](#packages-and-lock-files).

Outside the project, a local build can also install or update Blood in your own install, and adds
packages to your Blood package folder.

## Output

The program is named after the Golem project (`<name>`), not after the `name` in `package.blood`.
It is written to the project's own `artifacts/` directory, as is the JUnit report,
`artifacts/test-results/TEST-results.xml`. A successful build copies both to
`artifacts/projects/<name>/`. A failed build copies nothing, so look for the report of a failed test
in the project's `artifacts/test-results/`. To build more than one program from a workspace, give
each its own `--artifact-dir`: building a second program into the same directory removes the first.

The program is an x86-64 Linux binary. It needs **glibc 2.34 or newer** (Debian 12, not Alpine)
and a CPU with **AVX2**; `--env BLOOD_CPU=generic` lifts the CPU limit.

Blood has no coverage tool and `blood build` takes no version, so Golem produces **no coverage**
and does **not stamp a version** into the program.

## Which Blood is used

**In CI** (when the `CI` variable is set to a true value) nothing is taken from the runner: every
build downloads the latest release from GitHub, or only the requested version with `BLOOD_VERSION`,
so it needs network access. `--blood-dir` is ignored. The build runs the latest release unless the
project's `toolchain` or `BLOOD_VERSION` names another.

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

**Old versions.** Golem deletes none. When more than five are installed, the build says how many
and where. Remove the ones you no longer need by deleting their `toolchains/v<version>` directories,
keeping the default.

**Network.** CI builds need network access to GitHub. A local build needs it when Blood is not
installed yet, or for a version or package that is not downloaded yet; a failed update check only
warns. To build offline with `gol build blood`, also pass `--pull missing`: the default pull policy,
`always`, contacts the image registry.

### Fixing a version

- **For every build**, set `toolchain: "X.Y.Z"` in the manifest: `workspace.blood` for a workspace, or
  `package.blood` for a package on its own. In a member's `package.blood` it is an error. The
  version is downloaded if needed. A CI build first downloads the latest release all the same, and fails if it
  cannot; a local build still does its daily update.
- **For one build**, `gol build blood <name> --env BLOOD_VERSION=X.Y.Z` uses that version and
  overrides the `toolchain`. It downloads no other version and changes no default. Only this flag
  sets it: a `BLOOD_VERSION` in the environment of your shell or CI runner has no effect. `gol build`
  and `gol build projects` have no `--env` flag, so use `toolchain` with them.

With an install made by hand or by a package manager, a version that differs from the install is
downloaded inside the container on every build.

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

---

Blood logo from [`anomalyco/blood`](https://github.com/anomalyco/blood), MIT, © 2026 Anomaly.
