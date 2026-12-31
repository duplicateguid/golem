+++
title = "gol build"
description = "Build projects, container images, and Helm charts."
icon = "build"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 210
+++

## Synopsis

```bash
gol build [command] [flags]
```

## Description

Build projects, container images, or Helm charts. Without a subcommand, runs the **full build pipeline** in order:

1. Validate Helm charts (unless `--skip-validation`)
2. Build projects — runs an overriding `build-projects` task when one is defined, otherwise builds each detected project via its language default (`gol build <lang>`). An empty or absent `projects/` is skipped gracefully.
3. Generate repository SBOM (when `--generate-sbom` is set)
4. Build and package Helm charts
5. Build container images from `./images/`

## Previewing the build pipeline

Each built-in build step is overridden by a user-owned Taskfile task of the
step's name when one is defined. `--plan` (alias `--dry-run`) previews the
resolved pipeline without executing: each step is labelled **built-in** vs
**task**, and overriding steps show the exact `task <name> VAR=…` invocation the
run uses and the taskfile that defines the task. For example,
`--skip-validation` adds `SKIP_VALIDATION_ARG=--skip-validation` to every
overriding build task except the artifact-staging tasks, and `--generate-sbom` adds
`GENERATE_SBOM_ARG=--generate-sbom` to `build-images`:

```text
$ gol build --plan --skip-validation
Plan for: gol build
  ...
  2. Build projects   task       → task build-projects SKIP_VALIDATION_ARG=--skip-validation  (from golem-tasks.yaml)
```

If a task is defined in both the root `taskfile.yml` and an include, the row
lists both files and flags the conflict, because go-task rejects the duplicate
at run time.

```bash
# Preview which steps run as a built-in default vs an overriding task:
gol build --plan          # or --dry-run

# Preview only the container-image steps (build-images + stage-artifacts):
gol build images --plan
```

When resolving a step at run time, an overriding task (defined in the root
`taskfile.yml` or a flattened include) wins, else the built-in default runs.
`--plan` never touches the filesystem.

To take ownership of a step, use the [`gol eject`](../eject/) subcommands, which
materialize the named task the resolver then detects.

### Ejectable steps

| Step | Task name | Seeded default |
|------|-----------|----------------|
| Validate charts | `validate-charts` | `gol validate charts {{.SKIP_VALIDATION_ARG}}` |
| Build projects | `build-projects` / `build-<project>` | `gol build <lang> <project>` per project |
| Generate repo SBOM | `generate-sbom` | `gol build sbom --repo` |
| Build charts | `build-charts` | `gol build charts --skip-validation` |
| Stage artifacts | `stage-artifacts` / `stage-artifacts-<container>` | existing staging commands |
| Build images | `build-images` | `gol build images` (forwards `--generate-sbom` when set) |

`gol eject task` lists the ones it can move for you. Define any other yourself, under the name in the table. Only the full
`gol build` runs a `build-charts` or `build-images` task: `gol build charts` and `gol build images` run the
built-in step, although `gol build images --plan` shows the task.
[Change a build step](../../guides/change-a-build-step/) has examples.

### Build image registry

The default build images are:

| Command | Default image |
|---------|---------------|
| `gol build go` | `ghcr.io/duplicateguid/golem/build-go:1-latest` |
| `gol build java` | `ghcr.io/duplicateguid/golem/build-maven:1-latest` |
| `gol build dotnet` | `ghcr.io/duplicateguid/golem/build-dotnet:1-latest` |
| `gol build blood` | `ghcr.io/duplicateguid/golem/build-blood:1-latest` |
| `gol build python` | `ghcr.io/duplicateguid/golem/build-python:1-latest` |
| `gol build pnpm` | `ghcr.io/duplicateguid/golem/build-pnpm:1-latest` |
| `gol build charts` | `ghcr.io/duplicateguid/golem/golem-helm-build:1-latest` |

Every Golem release publishes these images. If you cannot pull them, build them locally (below)
or pass your own image with `--build-image` (`--helm-image` for charts).

#### Locally built default images

The images live in this repository under `images/build-<lang>/` and
`images/golem-helm-build/`. `gol build images build-go` tags the result without a
registry, which Podman stores as `localhost/build-go:1-latest`. With Docker, tag it under that
name yourself (`docker tag build-go:1-latest localhost/build-go:1-latest`).

When no image is given and `registries.pull` is unset, every builder checks the local image store
for the default's `localhost/` name (the published name with `ghcr.io/duplicateguid/golem/`
replaced by `localhost/`) and runs that copy when it is present, logging both names. To use the
published image instead, name it with `--build-image` (`--helm-image` for charts), for example
`--build-image ghcr.io/duplicateguid/golem/build-go:1-latest`, or remove the local copy
(`docker rmi localhost/build-go:1-latest`). `--pull-policy always` alone does not switch back.

In CI (`CI` set to a true value) there is no such check: the published default is always used.

A `localhost/` image cannot be pulled from anywhere, so for any `localhost/` image, default or
passed with `--build-image`/`--helm-image`, `--pull-policy always` is applied as `missing`.
`never` and `missing` are kept as given. Images on a real registry, including
`localhost:<port>/...`, keep the policy you chose; an explicit `--build-image` is never swapped
for a local copy.

When `registries.pull` is set in
[`config.yaml`](../../configuration/config-yaml/#build--publish-registries), only the **host** of a
fully-qualified image is swapped for it; the repository path and tag are preserved. For example,
`registries.pull: registry.example.com` pulls the Go default as
`registry.example.com/duplicateguid/golem/build-go:1-latest`. It is unset by default, and then
images are pulled exactly as named. Bare names, Docker Hub references and `localhost/` images are
never rewritten, so an unqualified `--build-image` resolves against Docker Hub when
`registries.pull` is unset.

### Rootless Podman

`build blood`, `build python`, `build pnpm`, `build charts` and chart validation run their container
as your user (`-u uid:gid`). Rootless Podman maps your user to container root, so the mounted project
would not be writable by that UID. When `docker --version` does not start with `Docker version`
(Podman prints `podman version` or, installed as a `docker` symlink, `docker version`) and
`docker info` reports a rootless engine, Golem also passes `--userns=keep-id`, which keeps your
UID inside the container. You set nothing.

Docker and rootful Podman get the same arguments as without this check, as does any host where
either query fails or takes longer than 10 seconds. The Docker CLI pointed at a Podman socket
reports itself as Docker, so it is not detected. `build go`, `java` and `dotnet` pass no `-u`
and need nothing extra.

## Flags

These flags apply to `gol build` and are inherited by subcommands:

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--skip-validation` | bool | `false` | Skip running validations before building |
| `--generate-sbom` | bool | `false` | Generate SBOMs for container images and the repository (used by CI/CD) |
| `--timeline` | bool | `false` | Print a [chart](#timeline-chart) of when each step ran, at the end |
| `--plan` | bool | `false` | Print the resolved build plan (built-in vs task, per step) without building |
| `--dry-run` | bool | `false` | Alias for `--plan` |

When `--skip-validation` is set, Golem passes `{{.SKIP_VALIDATION_ARG}}` through `task build-projects` to each generated per-project build task. Custom `build-<name>` commands should append `{{.SKIP_VALIDATION_ARG}}` when they call `gol build go`, `gol build python`, `gol build pnpm`, or similar validators.

### Progress Display

On a terminal, `gol build` shows its steps as a tree that updates in place: what is done, what is running and for how long, and what is still to come. The top line has the overall progress, with the time left once `gol` has [timed the same steps before](../../configuration/config-yaml/#saved-times), and the last lines of output are shown below the tree. When the command ends, a summary with one line per step stays in the scrollback.

In CI, when the output is piped, and with `--verbose`, the output is printed line by line instead.

Press `Ctrl+C` to stop. Golem waits for the running commands to end. Press it again to stop them at once.

#### When a Step Fails

Golem shows what failed, the file and line when the tool names them, the lines of code around it, the command that retries only the failed part, and the path of the full log:

```
  ✗ Build container images  3.0s · 3 of 4 images
    ├─ ✓ api                1.5s
    ├─ ✓ base               1.5s
    ├─ ✗ web                2.7s
    ╰─ ✓ worker             1.5s

╭─ web failed ───────────────────────────────────────────────╮
│ images/web/src/App.tsx:4:9                                 │
│ TS2322: Type 'string' is not assignable to type 'number'.  │
│                                                            │
│   3 │ export function App() {                              │
│ ▸ 4 │   const n: number = 'five'                           │
│     │         ^                                            │
│   5 │   return <p>{n}</p>                                  │
╰────────────────────────────────────────────────────────────╯

  Retry  gol build images web
  Log    logs/build-failure.log
```

Run [`gol explain`](../explain/) for an AI explanation of the failure.

#### Timeline Chart

`--timeline` prints a chart at the end that shows when each step ran, which helps to find what makes a build slow:

```bash
gol build --timeline
```

```
  Build projects          ━━━━━━━━━━━━━━━━━━━━━━━ 4.8s
    core                  ▆▆▆▆▆▆▆▆▆▆▆ 2.4s
    site                             ▆▆▆▆▆▆▆▆▆▆▆ 2.4s
  Build container images                         ━━━━━━━━━━━━━━ 3.1s
    base                                         ▆▆▆▆▆▆▆ 1.5s
    api                                                 ▆▆▆▆▆▆▆ 1.5s
                          0s        2s        4s        6s
```

To always print it, set `always-show-timeline: true` in your [config.yaml](../../configuration/config-yaml/).

### Pass-through arguments and `--env`

`--env KEY=VALUE` (repeatable) injects an extra environment variable into the build container as `-e KEY=VALUE`; repeat the flag for each variable — it is not comma-separated, so a value may itself contain commas (e.g. `--env GOFLAGS=-mod=mod,-x`). A bare `--env KEY` (no `=`) inherits `KEY` from the host environment. Caller values are appended after Golem's own `-e` flags, so a caller overriding one of Golem's own variables wins.

**Trailing `--` support by verb.** Passing arguments through after a trailing `--` is only reliable where the underlying build image's entrypoint tolerates unrecognised arguments. Today, that is:

| Verb | Supports trailing `--` today | Notes |
|------|-------------------------------|-------|
| `go` | ✅ Yes | Forwarded to `go build`/`go test`, as the [Go page](../../languages/go/#pass-through-arguments-and---env) describes |
| `pnpm` | ✅ Yes, build step only | Golem injects the args directly into the `pnpm run <build-script> -- <args...>` shell sequence it constructs; install, lint, and test never see them. The script also receives the `--` itself, so check that it still reads the options after it (see [pnpm](../../languages/pnpm/#pass-through-arguments-and---env)) |
| `java` | ✅ Yes | Forwarded to the Maven entrypoint |
| `dotnet` | ✅ Yes | Forwarded to the dotnet-sdk entrypoint |
| `blood` | ⚠️ Named channels only | `--test-arg`, `--lint-arg` and `--build-arg` only — see [Blood](../../languages/blood/#flags) |
| `python` | ⚠️ Named channels only | Free-form args are rejected; five explicit, repeatable channels are supported instead — see [Python](../../languages/python/#extra-arguments-and---env) |

`--env` is unaffected by this — it is a plain `docker run -e` flag that never reaches the entrypoint's argument parser, so it works for all six verbs today.

## Subcommands

### `gol build projects [name...]`

Build projects. When one or more names are given, each project is built
individually: an overriding `build-<name>` task runs when defined, otherwise the
project is built via its detected language default (`gol build <lang>
<name>`). Without names, all projects are built — running the `build-projects`
task when it is defined, otherwise each detected project under `projects/` via
its language default (using `builder.DetectProjectLanguage`).

An empty or absent `projects/` directory is skipped gracefully — it is not an
error. A named project whose language cannot be recognized (no `go.mod`,
`pom.xml`, `*.csproj`, `package.blood`, `pyproject.toml`, `package.json`, …) and that has no
overriding `build-<name>` task is a clear error: Golem cannot infer how to build
it, and reports *"no recognized build language; add an overriding build task or
run `gol generate all`"*.

```bash
gol build projects              # build all
gol build projects api          # build only 'api'
gol build projects api worker   # build 'api' and 'worker'
```

---

### `gol build images [name...]`

Build container images from subdirectories of `./images/` that contain a Dockerfile. When one or more names are given, only those images are built. Without arguments, all discovered images are built.

Artifacts are [staged](#artifact-staging) into each container's build context before the image is built.

```bash
gol build images
gol build images my-app
gol build images team/base/go
gol build images my-app --container-dir ./my-containers
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--container-dir` | string | `./images` | Path to the directory containing container definitions |

#### Dockerfile Discovery

The container directory is scanned recursively for directories containing a `Dockerfile`. Each image is named after its relative path from the container directory (e.g. `images/team/base/go/Dockerfile` → `team/base/go`).

When building a specific named image, a per-image staging task `stage-artifacts-<sanitized-name>` is invoked, where slashes become dashes (e.g. `team/base/go` → `stage-artifacts-team-base-go`). When building all images (no arguments), the global `stage-artifacts` task is invoked instead.

A task that is not defined is skipped with a message, and the image is still built.

#### Artifact Staging

Staging copies project output from `artifacts/projects/` into an image's folder, where `COPY` can reach it.
[Put a project into an image](../../guides/project-into-image/) shows how to set it up. What Golem generates
for it depends on how you ask:

| You | Generated `stage-artifacts-<name>` task | `COPY` source to use |
|---|---|---|
| Select the project for the image in the [`gol generate` wizard](../generate/#gol-generate--interactive-wizard) | Copies all of `artifacts/projects/<project>/` to `images/<name>/artifacts/<project>/`. The wizard also writes the label | `artifacts/<project>/<file>` |
| Write `COPY artifacts/projects/api/api ...`, build the project, then run `gol generate taskfile` | Copies that one file to `images/<name>/api`, the last part of the path, and changes the `COPY` line in your Dockerfile to `COPY api ...` | Already changed for you |
| The same, but with `gol generate all` | The same task, but the `COPY` line is not changed, so the build fails until you change it | `<file>` |
| Only add a `golem.depends-on` label | None. `stage-artifacts` does nothing | |

The path in a `COPY` line counts only if it exists in the repository and not in the image's folder, so build the
project first.

`LABEL golem.depends-on="api, worker"` is a comma-separated list of project names. The wizard writes it, and
[`gol ci detect`](../ci/) reports from it whether an image needs a project. It causes no copying.

{{< alert context="warning" >}}
The generated tasks have two gaps:

- **In a taskfile that already has a `stage-artifacts` task**, `gol generate` adds the task for the image but does not
  add it to the `deps` of `stage-artifacts`. `gol build images <name>` then stages the files, and `gol build` and
  `gol build images` do not.
- **After an update of Golem**, `gol update workspace` can offer a `taskfile.yml` change that removes those `deps`.
  With `--yes` it applies it.

Run `gol eject task stage-artifacts` to own the task, and list the image tasks under its `deps`. Golem then leaves
it alone.
{{< /alert >}}

#### Dockerfile Aliases

If a `Dockerfile.aliases` file exists in the same directory as a `Dockerfile`, each non-blank, non-comment line is treated as an alternative image name (alias). Comment lines start with `#`.

During `docker build`, every alias receives the full set of `-t` tags (semver, release, partial-version) in addition to the canonical image name derived from the directory path.

For example, given:

```text
images/team/base/python/3/
├── Dockerfile
└── Dockerfile.aliases
```

With `Dockerfile.aliases` containing:

```text
# Also tag as the unversioned python image
team/base/python
```

The build produces tags for both `team/base/python/3:*` (canonical) and `team/base/python:*` (alias).

> **Note:** Aliases are not independently addressable. Running `gol build images <alias>` does not work — only the canonical name (from the directory path) can be used to target a specific image.

#### Docker Network Mode

By default, Golem passes `--network=host` to all `docker build` invocations. This makes `RUN` steps (package restores, dependency downloads, etc.) use the host machine's network stack instead of Docker's isolated bridge network.

This setting exists because Docker's default bridge network frequently cannot reach internal registries (e.g. Artifactory, private NuGet feeds) in WSL2 environments behind corporate VPNs such as Cisco AnyConnect. The `--network=host` flag bypasses the bridge and resolves these timeouts.

To disable this behavior, set `docker-network-host: false` in your [config.yaml](../../configuration/config-yaml/):

```yaml
docker-network-host: false
```

> **Note:** On macOS and Windows, Docker Desktop treats `--network=host` as a no-op, so this setting has no practical effect on those platforms.

---

### `gol build charts`

Validate (lint + template checks) and package all Helm charts using a Docker container.

```bash
gol build charts
gol build charts --helm-image my-registry/golem-helm-build:latest
gol build charts --helm-image golem-helm-build:local --pull-policy never
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--helm-image` | string | *(built-in default)* | Docker image used to validate and build Helm charts |
| `--pull-policy` | string | `always` | Docker pull policy for the golem-helm-build image (`always`, `missing`, `never`); `always` is applied as `missing` for a `localhost/` image |

Both `--helm-image` and `--pull-policy` apply to the validation step as well as the build step.

The build step is self-sufficient: it generates values schemas, runs
`helm dependency update` and packages. It does not depend on `gol validate charts` having run first, so
`gol build charts --skip-validation` produces complete chart packages.

A chart that keeps subcharts in its `charts/` directory must declare them in its
`Chart.yaml`, and only the packaged chart gets the build's version. See
[Subcharts](https://github.com/duplicateguid/golem/blob/main/images/golem-helm-build/README.md#subcharts)
in the golem-helm-build README.

When `--helm-image` is omitted, both steps use the default image with its host
replaced by `registries.pull`. The full build pipeline uses the same default.
An explicit `--helm-image` is used unchanged, even when it names the original
built-in default.

---

### `gol build haul`

Build a haul from a hauler component manifest. This syncs the manifest into a local
hauler store and saves it as a compressed `.tar.zst` archive.

The component manifest is a YAML file (e.g. `my-app.component.yaml`) that declares
container images, Helm charts, and files to include in the haul. By default, Golem
auto-detects a `*.component.yaml` file in the current directory.

```bash
gol build haul
gol build haul --component-file my-app.component.yaml
gol build haul --output /tmp/my-bundle.tar.zst
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--component-file` | string | _(auto-detect `*.component.yaml`)_ | Path to the hauler component manifest |
| `--output` | string | `./artifacts/haul/bundle.tar.zst` | Output path for the bundle archive |
| `--store-dir` | string | `./artifacts/haul/store` | Hauler store working directory |

---

### `gol build plugin <name>`

Build a Golem plugin for distribution. Reads the plugin's `version.yaml`, runs its Taskfile `build` task, stamps the version into `plugin.yaml`, and packages the result as a platform-specific tarball.

```bash
gol build plugin cluster
gol build plugin report --skip-validation
gol build plugin my-plugin --project-dir ./projects/golem-my-plugin --artifact-dir ./out
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/golem-<name>` | Path to the plugin project directory (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/golem-<name>` | Artifact output directory |
| `--no-descriptor` | bool | `false` | Do not write the `golem-plugins.yaml` repository and release descriptors |

The build pipeline:

1. Reads `version.yaml` (`major`, `minor`, `patch`) from the project directory
2. Runs `task build` using the plugin's `Taskfile.yml` (Go plugins compile via `gol build go`; Taskfile plugins use a no-op)
3. Stamps the computed version into `plugin.yaml`
4. Creates `golem-plugin-<name>-<os>-<arch>.tar.gz` in the artifact directory, marked prebuilt when it holds the command
5. Copies test results to the artifact directory
6. Records the plugin in the repository's `golem-plugins.yaml` and writes the release descriptor (`golem-plugins.yaml`, with the plugin's `version`, `golemVersion` and `platforms`) to the artifact directory, unless `--no-descriptor` is given. See [The repo descriptor](../../plugins/writing/publishing/#the-repo-descriptor).

The `--skip-validation` flag (inherited from `gol build`) is forwarded to the Taskfile build task.

---

### `gol build plugin-descriptor`

Writes the `golem-plugins.yaml` of a release that carries several plugins. It takes the
repository's root descriptor and overlays the `version`, `golemVersion` and `platforms` of each
fragment written by `gol build plugin` on the matching entry. Directories are searched for
`golem-plugins.yaml` files; root entries without a fragment are left out.

```bash
gol build plugin-descriptor --out release/golem-plugins.yaml ./artifacts/projects
gol build plugin-descriptor --root ../plugins --out out.yaml a/golem-plugins.yaml
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--out` | string | | File to write the release descriptor to (required) |
| `--root` | string | `.` | Directory holding the repository's `golem-plugins.yaml` |

It fails if no fragment is found, if a fragment names a plugin the root descriptor does not list,
or if two fragments give one plugin different versions.

---

### `gol build sbom`

Generate Software Bill of Materials (SBOM) for the repository and container images. This runs independently after individual build subcommands, making it suitable for CI workflows that build projects individually.

By default, it generates both a repository SBOM (by scanning the repo filesystem) and image SBOMs (for any container images defined in the `images/` directory). Use `--repo` or `--images` to generate only one type.

```bash
gol build sbom                          # generate repo + image SBOMs (default)
gol build sbom --repo                   # repo/filesystem SBOM only
gol build sbom --images                 # image SBOMs only
gol build sbom --output-dir ./my-sboms  # custom output directory
gol build sbom --clean=false            # keep existing output dir
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--repo` | bool | `false` | Generate only the repo/filesystem SBOM |
| `--images` | bool | `false` | Generate only image SBOMs |
| `--output-dir` | string | `artifacts/sboms` | SBOM output directory |
| `--container-dir` | string | `./images` | Container directory for image discovery |
| `--clean` | bool | `true` | Remove existing output directory before generating |

SBOMs are generated in [SPDX](https://spdx.dev/) JSON format (`spdx-json`) using [syft](https://github.com/anchore/syft), and written as `<name>-<semver>-sbom.spdx.json`. Golem's build workflows pin the **syft binary** with an explicit `syft-version` input on `download-syft`, equal to the toolchain manifest's `anchore/syft` pin, so the binary is deterministic rather than floating. Discovered SBOMs are consumed by [grype](https://github.com/anchore/grype) (see `gol validate security`), which writes a SARIF report as a local file artifact.

#### Behavior

1. **Default (no flags)** — both repo and image SBOMs are generated.
2. **`--repo`** — generates only the repo/filesystem SBOM. Scans the repo filesystem, [skipping stale paths](#what-a-repository-scan-skips), and writes `<repo-name>-<semver>-sbom.spdx.json`. Useful in CI when Docker images haven't been built yet.
3. **`--images`** — generates only image SBOMs. Useful in CI after Docker images have been built.
4. **Image SBOMs are best-effort** — each image is checked in the local Docker daemon (`docker image inspect`). If the image exists with the computed semver tag, an SBOM is generated. If not, the image is skipped with an informational log.

This allows CI to split SBOM generation across jobs:

```yaml
# In build_golem job (Go binary built, no Docker images yet):
- run: gol build sbom --repo

# In build_docker job (Docker images built):
- run: gol build sbom --images
```

#### The scan SBOM

Each SBOM, repository or image, comes with a second file written by the same syft run:

```
artifacts/sboms/<name>-<semver>-sbom.spdx.json       # the published SBOM
artifacts/sboms/scan/<name>-<semver>-sbom.syft.json  # read by gol validate security
```

With `--output-dir`, the `scan/` folder is created inside that directory. SPDX has no place for
the function symbols of Go binaries, which grype uses to drop advisories for vulnerable code
that is not linked in. Golem therefore runs syft with `SYFT_GOLANG_CAPTURE_SYMBOLS=all` and
writes syft's own format too, which carries them.
[`gol validate security`](../validate/#which-file-grype-reads) scans that file.

Removing unreachable findings needs syft 1.48.0 or newer and grype 0.116.0 or newer. An older
syft ignores the setting. Both files are still written with Golem's minimum syft, but Go
findings are then reported for the whole module.

Symbol capture also changes the `SPDXID` of the packages found in Go binaries in the published
SBOM. Anything that compares those ids with the ids in an SBOM from an earlier `gol` sees
different values.

Golem's release workflows do not publish the scan file: they attach the files directly in the
SBOM folder, not those in `scan/`. The CI artifacts `sbom-repo` and `sbom-images` upload the
whole of `artifacts/sboms/`, so they carry the scan files and are larger. A workflow of your own
that publishes `artifacts/sboms/**` publishes them too; name `artifacts/sboms/*.spdx.json`
instead.

#### What a repository scan skips

The repository SBOM, and the folder scan that [`gol validate security`](../validate/#gol-validate-security)
falls back to, report on the checked-out source and the current build output.

The `scan.exclude` list of your [`config.yaml`](../../configuration/config-yaml/#scan-exclusions)
starts out with these, and editing it changes them:

- `.git/`;
- the reports in `artifacts/sboms/`, `artifacts/sarif/` and `artifacts/logs/`.

Golem always works these out and skips them:

- linked git worktrees inside the repository, such as `.claude/worktrees/<name>/`;
- every `test-results/` folder below `artifacts/`;
- in `artifacts/projects/<project>/`, a file or folder that the build manifest
  (`.golem-artifacts.json`) does not list **and** that is older than the manifest. A folder is
  as old as the newest thing in it;
- the pnpm store `<project>/.pnpm-store` of a project folder, when
  [it only caches what is installed elsewhere](#the-pnpm-store).

Both also skip the paths in the repository's
[`scan.exclude`](../../configuration/golem-yaml/#scan-exclusions) and any you added to your own
list.

Everything else is scanned, including the binaries of the current build. `gol build sbom` prints
how many paths it skipped. Without `--verbose` it also names each path skipped only because you
added it to your own list; `--verbose` lists the others.

The age rule has limits:

- A file built before `gol build` runs in the same task, or copied there with its old
  timestamp (`cp -p`), is skipped. A file added after the build is scanned.
- A file the manifest lists stays in the scan until its project is rebuilt, even if the source
  has changed since.
- A project folder without a manifest is scanned whole, as is the rest of `artifacts/`, such as
  old packages in `artifacts/charts/`. Builds defined in your own taskfile write no manifest.

{{< alert context="warning" >}}
Two cases change what is skipped:

- **Repository path containing `[`, `{` or `\`** (the path itself, or what it links to): syft
  and grype ignore the exclusions, so stale paths are scanned. Golem logs this.
- **`exclude:` in `.syft.yaml` or `.grype.yaml`**: the paths Golem passes replace that list,
  so its entries no longer apply. Move them to `scan.exclude` in `.golem.yaml`.
{{< /alert >}}

##### The pnpm store

`<project>/.pnpm-store` is where `gol build pnpm` keeps downloaded packages by default. What is
installed in `node_modules` is scanned, so the store would count the same files again, along with
older downloads. It is skipped only when all of these hold:

- `<project>` is a folder directly inside the projects directory, and it holds both
  `.pnpm-store` and `node_modules`;
- `<project>/node_modules/.modules.yaml`, which pnpm writes on install, names a
  `virtualStoreDir` that is not inside a `.pnpm-store`;
- that `virtualStoreDir`, taken relative to `node_modules` and with links resolved, is an
  existing directory inside the repository. One outside it, such as a container's `/tmp/vs`,
  is not scanned;
- neither your own `scan.exclude` list nor the one in `.golem.yaml` names that `virtualStoreDir`
  or a folder above it. Excluding a project's `node_modules` keeps its store in the scan; exclude
  the store too to skip both;
- the store holds no `<store>/*/links` folder. pnpm keeps a global virtual store there, and a
  sibling project that uses this store with `--store-dir` has its packages only in it;
- no link in the project folder, outside the store itself, leads into a `.pnpm-store`.

Otherwise the store is scanned, because the installed packages may only be in it. That includes a
project folder that cannot be read in full. A store in the project under another name, set with `--store-dir`,
is always scanned: add it to [`scan.exclude`](../../configuration/golem-yaml/#scan-exclusions)
if you want it skipped.

---

### `gol build go [name]`

Build a Go executable or library, for one or more platforms.

```bash
gol build go myapp
```

See [Go](../../languages/go/) for how to set up the project, the flags and more examples.

---

### `gol build java [name]`

Build a Java project with Maven, in a container.

```bash
gol build java myapp
```

See [Java](../../languages/java/) for how to set up the project, the flags and more examples.

---

### `gol build dotnet [name]`

Publish or pack a .NET project, as its `build-config.yaml` lists.

```bash
gol build dotnet myapp
```

See [.NET](../../languages/dotnet/) for how to set up the project, the flags and more examples.

---

### `gol build blood [name]`

Check, test, lint and build a Blood project (pre-alpha).

```bash
gol build blood app
```

See [Blood](../../languages/blood/) for how to set up the project, the flags and more examples.

---

### `gol build python [name]`

Test and lint a Python project, and optionally build a wheel or a standalone binary.

```bash
gol build python mytool
```

See [Python](../../languages/python/) for how to set up the project, the flags and more examples.

---

### `gol build pnpm [name]`

Install, lint, build and test a pnpm frontend project.

```bash
gol build pnpm web-app
```

See [pnpm](../../languages/pnpm/) for how to set up the project, the flags and more examples.

---

## Examples

### Full Build Pipeline

```bash
gol build
```

### Build Without Validation

```bash
gol build --skip-validation
```

### Build a Specific Go Project

```bash
gol build projects api
```

### Build Multiple Projects

```bash
gol build projects api worker
```

### Build a Single Container Image

```bash
gol build images my-app
```

### Build Multiple Container Images

```bash
gol build images my-app sidecar
```

### Build Only Container Images

```bash
gol build images
```

## Command Logging

Every `gol build` invocation (including subcommands) automatically saves its full output to a log file in the `./logs/` directory. Two files are maintained per invocation:

| File | Description |
|------|-------------|
| `logs/build-success.log` | Output from the last **successful** build |
| `logs/build-failure.log` | Output from the last **failed** build |

Each log file includes a header block:

```
=====================================
Golem Build Log
Command: gol build go myapp
Status:  SUCCESS
Date:    2026-03-12T23:30:00Z
=====================================
```

The `logs/` directory is added to `.gitignore` by `gol generate all`.

## See Also

- [`gol validate`](../validate/) — Run validation checks separately
- [`gol publish`](../publish/) — Publish built artifacts
- [`gol deploy`](../deploy/) — Build, push, and deploy to a cluster
