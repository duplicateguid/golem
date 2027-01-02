+++
title = "Blood"
description = "What a Blood project needs, which compiler a build uses, packages and lock files."
icon = "bloodtype"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2027-01-01T00:00:00+00:00"
draft = false
toc = true
weight = 140
+++

{{< blood-banner >}}
**CI builds use the Blood release that the build image holds.** Blood is pre-alpha and changes
almost daily, with no backward compatibility. Golem moves the image to the newest release about once
a week, so **CI builds are not reproducible**: the same commit can pass today and fail after the image
is next published. Local builds use your own install if you have one, which can be older or newer
than the image's. This will change once Blood is stable.

To fix the version, set `toolchain` in the [manifest](#fixing-a-version), or pass
`--env BLOOD_VERSION=X.Y.Z` to `gol build blood`. To try a release that is newer than the image's,
pass `--update-blood`. A `toolchain` that builds today can be [refused later](#fixing-a-version).
{{< /blood-banner >}}

Check, test, lint and build a [Blood](https://github.com/anomalyco/blood) project inside the
`build-blood` container image.

## What your project needs

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| `package.blood` or `workspace.blood` in the project directory | Always | The directory is not a Blood project, and `gol build blood` fails |
| `entry` in `package.blood`, or `--entry` | You want a program | The project counts as a [library](#projects-libraries-and-workspaces): it is checked, tested and linted, but not built |
| `package.lock` | A package has a dependency that Blood downloads, such as one of Blood's own packages | `blood check` fails. Run `blood pkg lock` and commit the file |
| `toolchain` in the manifest | You want a [fixed compiler version](#fixing-a-version) | CI builds with the image's release, a local build with your installed one, else the image's |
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

1. Chooses the compiler, and downloads one only if needed: see [Which Blood is used](#which-blood-is-used).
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

The `build-blood` image holds one Blood release, which its
[Dockerfile](https://github.com/duplicateguid/golem/blob/main/images/build-blood/Dockerfile) names
with its hash. A build that brings no install of its own uses that release and downloads no compiler.
A weekly workflow moves the image to the newest release: see
[Golem's Own CI](../../contributing/golem-own-ci/#the-weekly-image-refresh).

These choose another one:

- `--env BLOOD_VERSION=X.Y.Z` uses that version, downloading it unless it is the image's, or the
  build mounts an installer's root that already has it. It also overrides the project's
  [`toolchain`](#fixing-a-version).
- A `toolchain` in the manifest that differs from the compiler is downloaded.
- `--update-blood` uses the latest release. It installs one only when it is newer than the image's,
  or when you already have an install that it can update.

### In CI

When the `CI` variable is set to a true value, nothing is taken from the runner, and `--blood-dir` is
ignored. The build uses the image's release. CI pulls the image by a
[rolling tag](../../cli-reference/build/#build-image-registry), so the compiler moves when Golem
publishes its images.

### On your machine

Outside CI, the build uses your own Blood install. It is mounted into the container, not copied.
On an x86-64 Linux host, Golem takes the first complete install (`blood` with
`std-store/sysroot.k2` beside it) from:

1. `--blood-dir`: the directory holding `blood`, or an installer's root such as `~/.blood`. A
   directory without a complete install is an error: Golem does not fall back to another install.
   So is one that leads to a `blood` in a version directory other than the default of its install,
   such as `~/.blood/toolchains/v0.0.27`, or a `bin/blood` or `default` link to it, when
   `~/.blood/default` leads to another version: use `--env BLOOD_VERSION=X.Y.Z` for that.
   An empty value (`--blood-dir ""`) mounts nothing from the host.
2. `blood` on `PATH`, with symlinks resolved.
3. [mise](https://mise.jdx.dev), when `mise` is on `PATH`: Golem runs `mise which blood` in the
   project directory, so the project's own mise configuration picks the version. This finds Blood
   also when only mise's shims are on `PATH`. Golem does not ask mise with `--update-blood`,
   `--env BLOOD_VERSION` or `--env BLOOD_UPDATE=1`.
4. `~/.blood`.

A `blood` on `PATH` that lies in a non-default version directory of an install made by Blood's
installer is not an error: Golem mounts the whole install, and the build uses its default version,
not that one, unless `BLOOD_VERSION` or the project's `toolchain` pin names another.

If there is none, Golem creates `~/.blood`, and the build uses the image's release. Once
`--update-blood` has installed a newer release there, later builds use that install. On other hosts,
such as a Mac, your own install cannot run in the container: without `--blood-dir` (which must then
hold an x86-64 Linux install), Golem uses a separate install in `golem/blood` in your user cache
directory, with the same rules.

{{< alert context="warning" >}}
**If mise fails, the build goes on without it.** When `mise which blood` fails or takes more than
5 seconds, for example because mise does not trust the project's `mise.toml`, or when it names
something that is not a complete install, Golem uses `~/.blood` or the image's Blood instead. It says
why only with `--verbose`. The build's `Using blood X.Y.Z` line shows the version it used.
{{< /alert >}}

### Installing Blood

[mise](https://mise.jdx.dev) is the recommended way to install Blood on your machine:

```bash
mise use --global blood
```

mise hides a release until it is a day old; set `MISE_MINIMUM_RELEASE_AGE=0s` to get a newer one.
Golem mounts such an install read-only and never updates it: update it with mise.

Blood's own installer works too. Golem then keeps that install up to date, as described below.

### How an install is treated

| Install | Recognised by | Mounted | Updated |
|---------|---------------|---------|---------|
| By Blood's installer | the binary is in `<root>/toolchains/v<version>/` and `<root>/default` leads to a version directory directly inside the same `<root>/toolchains`, and `<root>` is not `/`, your home folder or a parent of it | the root, writable | yes, at most daily |
| By hand, mise or a package manager | anything else | the binary's directory, read-only | no; used as it is, and once a day the build says when a newer release exists |

**Daily update.** For an install made by Blood's installer, a local build installs the latest release
when no successful check for one is recorded, or the last one is 24 hours old or more. The installer
makes it the default, so `blood` in your terminal moves with it. If the update fails, for example
offline, the build warns and uses the installed version.

`--update-blood` checks now instead of waiting, and the build fails if it cannot. It cannot update
an install that `--blood-dir` or `PATH` leads to and that was made by hand, by mise or by a package
manager, and stops with an error for one.

**Old versions.** Golem deletes none. When more than five are installed, the build says how many
and where. Remove the ones you no longer need by deleting their `toolchains/v<version>` directories,
keeping the default.

**Network.** A build that uses the image's release, or an installed one, needs no network for the
compiler. It needs it for a version or package that is not downloaded yet, and for `--update-blood`;
a failed daily check only warns. To build offline with `gol build blood`, also pass `--pull missing`:
the default pull policy, `always`, contacts the image registry.

**Another release repository.** `--env BLOOD_TOOLCHAIN_REPO=<owner>/<repo>`, or
`BLOOD_RELEASE_REPO`, names where releases come from. The image's release is from `anomalyco/blood`,
so the build installs from your repository only with `--env BLOOD_VERSION=X.Y.Z` or
`--env BLOOD_UPDATE=1`; without either, and with no install of your own, it still uses the image's.

### Fixing a version

- **For every build**, set `toolchain: "X.Y.Z"` in the manifest: `workspace.blood` for a workspace, or
  `package.blood` for a package on its own. In a member's `package.blood` it is an error. The
  version is downloaded if needed; a local build with an install made by Blood's installer still does
  its daily update.
- **For one build**, `gol build blood <name> --env BLOOD_VERSION=X.Y.Z` uses that version and
  overrides the `toolchain`. It downloads no other version and changes no default. Only this flag
  sets it: a `BLOOD_VERSION` in the environment of your shell or CI runner has no effect. `gol build`
  and `gol build projects` have no `--env` flag, so use `toolchain` with them.

**Old pins.** Blood refuses a `toolchain` older than the minimum that the running compiler accepts:
0.0.30 refuses every pin older than 0.0.30. So a pin that works today can be refused after the next
weekly image, with no change in your repository. Only `--env BLOOD_VERSION=X.Y.Z` keeps a version
working: raise the pin, or build with that flag. With `gol build` and `gol build projects`, put that command in a
`build-<name>` task.

When the build mounts an install read-only (one made by hand, by mise or by a package manager), a
`toolchain` that differs from that install, and a `BLOOD_VERSION` other than the image's, are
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
install made by hand, by mise or by a package manager is read-only, but the package folder is writable
either way. A project's mise configuration that you trust can name any install, and one laid out like
the installer's is mounted writable with its whole root, even when that is a folder above the project.
Golem never mounts `/`, your home folder (with symlinks resolved) or a parent of it writable as
an install: it mounts only the version directory, read-only, and does not update it.

`--blood-dir ""` mounts neither: the build uses the image's Blood and downloads its packages again. The flag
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
| `--update-blood` | bool | `false` | Use the latest Blood release now, not the image's or the one of the last daily check |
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
gol build blood tools --entry cli.main
```

---

Blood logo from [`anomalyco/blood`](https://github.com/anomalyco/blood), MIT, © 2026 Anomaly.
