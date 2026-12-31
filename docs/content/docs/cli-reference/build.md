+++
title = "gol build"
description = "Build projects, container images, and Helm charts."
icon = "build"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-30T00:00:00+00:00"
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

Artifacts are staged into each container's build context before the image is built.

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
6. Records the plugin in the repository's `golem-plugins.yaml` and writes the release descriptor (`golem-plugins.yaml`, with the plugin's `version`, `golemVersion` and `platforms`) to the artifact directory, unless `--no-descriptor` is given. See [The repo descriptor](../../plugins/publishing/#the-repo-descriptor).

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
gol build sbom --no-clean               # keep existing output dir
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

Build a Go project for one or more platforms. Project type is automatically detected based on whether the project root (or `cmd/`) contains a `package main`. When `--build-package` names a local directory such as `./cmd/myapp`, a `.go` file, or an import path inside the project's module, that package is inspected instead, and the build fails if it holds no `package main` rather than silently producing no binary. Any other `--build-package` value (a `...` pattern or an import path outside the module) cannot be inspected and requires an explicit `--type`. Use `--type` to override inference.

- **Executable** (default for projects with `package main`): builds one binary per requested platform (`linux/amd64` and `windows/amd64` by default), then runs tests.
- **Library** (no `package main`): runs `go vet` and tests with coverage output; no binary is produced.

Builds run inside a Docker container by default, matching CI behaviour. Use `--local` to build with the host Go toolchain instead.

When building in a container, the host's Go build and module caches are automatically mounted into the container (auto-discovered via `go env GOCACHE` / `go env GOMODCACHE`), dramatically speeding up repeated builds. Override with `--go-cache-dir` / `--go-mod-cache-dir` if needed.

**Monorepo sibling modules.** If the project's `go.mod` contains a local `replace` directive pointing at a sibling in-repo module (e.g. `replace example.com/projects/updaterlib => ../updaterlib`), the replace target is automatically bind-mounted **read-only** into the container at the path where Go resolves it (relative to `/app`), so the dependency builds without vendoring, publishing, or a bespoke `docker run`. This requires no extra flags — `gol build go azdoctl` just works. Only relative replace paths (`./`, `../`) are supported; absolute paths and module-version replacements are ignored.

**Cross-compiling with `--platforms`.** `--platforms` takes a comma-separated list of `<goos>/<goarch>` pairs and defaults to `linux/amd64,windows/amd64`. Each component must be lowercase alphanumeric — which every Go port is (`linux`, `darwin`, `js`, `wasip1`, `amd64`, `arm64`, `386`, `ppc64le`, `riscv64`, …) — so a typo or stray quoting is rejected up front rather than producing a strange artifact filename. There is no allowlist of known platforms, so ports Go adds later work without a Golem release. Binaries keep their historical names for the two default targets (`<name>` and `<name>.exe`); any other platform is written as `<name>-<goos>-<goarch>` (plus `.exe` on Windows), e.g. `<name>-linux-arm64`. Only `linux/amd64` can run tests inside the build image, so it validates the build whenever it is in the list, regardless of its position.

If a container build's `--platforms` list contains no `linux/amd64`, nothing could execute the test binary, so Golem fails immediately — before starting any container — with:

```
cannot run tests for platforms [windows/amd64, darwin/arm64]: the Go build image only executes
linux/amd64 binaries; re-run with --skip-validation to build without validating, or include
"linux/amd64" in --platforms
```

Add `linux/amd64` to the list to keep validating, or pass `--skip-validation` to build the cross targets without running tests. `--local` is unaffected: it cross-compiles with `go build` but runs `go test` natively on the host, so any platform list validates there.

```bash
gol build go myapp --platforms linux/amd64,linux/arm64
gol build go myapp --platforms linux/amd64,linux/arm64,darwin/arm64
gol build go myapp --platforms darwin/arm64 --skip-validation
```

**Forwarding arguments to `go test` with `--test-arg`.** `--test-arg` is repeatable, one value per occurrence (`--test-arg -race --test-arg -tags=integration`, never a single space-joined value). Values are forwarded to `go test` only, never `go build`, on both the container and `--local` paths. Requires build image version 2.2.0 or newer; against an older image the flag is treated as an unrecognised build argument. Prefer the `-flag=value` form (`-tags=integration`) over `-flag value`, because the image treats any argument not starting with `-` as a package pattern.

```bash
gol build go myapp --test-arg -race --test-arg -tags=integration
```

**Pass-through args and `--env`.** Arguments after a trailing `--` are forwarded verbatim to the build image's `build.sh` entrypoint (or to the host Go toolchain with `--local`). Verbatim forwarding on the container path requires build image version 2.2.1 or newer: images 2.2.0 and older re-parsed their own arguments with `eval`, so a value containing `$(...)`, `$VAR`, a glob, a pipe or spaces was evaluated or split before it reached `go` — for example `-ldflags '-X main.version=$BUILD_ID'` was split into separate arguments and the build failed with `malformed import path`. On the container path, the image forwards unrecognised args to `go build` for executable projects and to `go test` for library projects, so use `--test-arg` above to target `go test` for executables. `--env KEY=VALUE` (repeatable) injects an extra environment variable into the build container as `-e KEY=VALUE`; repeat the flag for each variable — it is not comma-separated, so a value may itself contain commas (e.g. `--env GOFLAGS=-mod=mod,-x`). A bare `--env KEY` (no `=`) inherits `KEY` from the host environment. Caller values are appended after Golem's own `-e` flags, so a caller overriding one of Golem's own variables wins. With `--local`, `--env` is applied to the environment of every step — `go build`, `go test`, and `go vet` alike — matching the container path, where `docker run -e` necessarily applies to the whole container.

**Mounting the whole repository with `--mount-repo`.** By default only the project is mounted, at `/app`. With `--mount-repo` the git repository root is mounted read-only at `/repo`, the project is mounted read-write on top of it at its own path (for example `/repo/projects/golem`), and the build runs from there, so tests that read files elsewhere in the repository through relative paths find them. Artifacts, test results and coverage are written to the same host paths as without the flag. Golem adds `-buildvcs=false` to the build, because Go would otherwise try to stamp version-control data from the mounted `.git`, unless a `-buildvcs` value is already set through pass-through args or `--env GOFLAGS=...`. The flag fails with an error when the project is not inside a git repository, and has no effect with `--local`. It needs a build-go image whose `build.sh` runs from `$ENTRYPOINT_WORKDIR`; older images always run from `/app`. With the flag, `--env ENTRYPOINT_WORKDIR=...` is an error. Without it the value is passed through, and `build.sh` also changes into that directory. Golem's own CI builds itself with it: `gol build go golem ... --mount-repo`.

**Operand ordering on executable builds.** For executable projects, pass-through args are placed after Golem's own flags but *before* the build package on the `go build` command line, because `go build` stops parsing flags at the first non-flag operand — a flag placed after the package would instead be read as another package path and fail with `malformed import path`. On `go test` (library projects, or `--test-arg` on any project), pass-through args remain trailing, since `go test` keeps parsing flags after the package pattern.

```bash
gol build go myapp -- -trimpath
gol build go myapp --env GOFLAGS=-mod=mod -- -trimpath -tags=prod
```

**Trailing `--` support by verb.** The pass-through mechanism above is only reliable where the underlying build image's entrypoint tolerates unrecognised arguments. Today, that is:

| Verb | Supports trailing `--` today | Notes |
|------|-------------------------------|-------|
| `go` | ✅ Yes | Forwarded to `go build`/`go test` as described above |
| `pnpm` | ✅ Yes, build step only | Golem injects the args directly into the `pnpm run <build-script> -- <args...>` shell sequence it constructs; install, lint, and test never see them (see [`gol build pnpm`](#gol-build-pnpm-name)) |
| `java` | ✅ Yes, requires build image 2.2.0 or newer | Forwarded to the Maven entrypoint |
| `dotnet` | ✅ Yes, requires build image 2.2.0 or newer | Forwarded to the dotnet-sdk entrypoint |
| `blood` | ⚠️ Named channels only | `--test-arg`, `--lint-arg` and `--build-arg` only — see [`gol build blood`](#gol-build-blood-name) |
| `python` | ⚠️ Named channels only | Free-form args are rejected; five explicit, repeatable channels are supported instead — see the [`gol build python`](#gol-build-python-name) section below |

`--env` is unaffected by this — it is a plain `docker run -e` flag that never reaches the entrypoint's argument parser, so it works for all six verbs today.

```bash
gol build go myapp
gol build go myapp --local
gol build go myapp --type library
gol build go --project-dir ./projects/myapp --binary-name myapp
gol build go myapp --build-image localhost/build-go:dev --pull never
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Go project directory (derived from positional name if not set) |
| `--binary-name` | string | `<name>` | Output binary name (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for container builds. Prefix with `localhost/` for local images (e.g. `localhost/build-go:dev`) |
| `--coverage-path-prefix` | string | | Rewrite `coverage.out` paths from project-dir basename to this prefix |
| `--type` | string | *(auto-detected)* | Project type: `executable` or `library` |
| `--local` | bool | `false` | Build with the host Go toolchain instead of in a container |
| `--pull-policy` | string | `always` | Docker pull policy for the build image (`always`, `missing`, `never`). Alias: `--pull` |
| `--go-cache-dir` | string | *(auto-discovered)* | Host Go build cache directory to mount into the container |
| `--go-mod-cache-dir` | string | *(auto-discovered)* | Host Go module cache directory to mount into the container |
| `--build-package` | string | `.` | Go package path to build (e.g. `./cmd/myapp`). A local path is also where project-type detection looks for `package main` |
| `--platforms` | stringSlice | `linux/amd64,windows/amd64` | Comma-separated `<goos>/<goarch>` cross-compile targets |
| `--test-arg` | stringArray | *(none)* | Extra argument forwarded to `go test` only (repeatable, one value per occurrence). Requires build image v2.2.0+ |
| `--mount-repo` | bool | `false` | Mount the git repository root read-only into the build container and build the project from its path inside it (see below) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips test execution. For libraries, only `go vet` remains; for executables, only binary compilation runs.

---

### `gol build java [name]`

Build a Java/Maven project using a containerized Maven build. Project type is automatically detected based on the `<packaging>` element in `pom.xml`. Use `--type` to override inference.

For both executable and library types, the Maven goal is `package`. The main benefit of type detection is convention-based defaults and messaging. Spotless code formatting runs locally when `M2_HOME` is set.

**`--env`.** `--env KEY=VALUE` (repeatable) forwards an extra `-e KEY=VALUE` to the build container, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

```bash
gol build java myapp
gol build java myapp --type library
gol build java --project-dir ./projects/myapp --project-name myapp
gol build java myapp --env MAVEN_OPTS=-Xmx2g

gol build java myapp --env MAVEN_OPTS=-Xmx2g -- -DskipITs
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Java project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for build output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for Maven builds |
| `--build-args` | string | | Additional Maven arguments |
| `--container-mount-dir` | string | *(built-in default)* | Mount directory inside container |
| `--type` | string | *(auto-detected)* | Project type: `executable` or `library` |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) passes `-DskipTests` to Maven.

---

### `gol build dotnet [name]`

Build a .NET project using the dotnet-sdk container. The commands to run are determined by the `build-config.yaml` file in the project directory:

- `publish` entries → runs `dotnet publish`
- `pack` entries → runs `dotnet pack`
- both → runs both `publish` and `pack`

The project directory must contain a `.sln` file and a `build-config.yaml`. If the yaml file is missing, the command fails with a suggested example based on your project structure.

> **Renamed in 1.8.0.** `build-config.yaml` was called `project-build-config.yaml` before Golem 1.8.0. The old name is not read; a project that has only the old file fails with a message asking to rename it. If you pin the build image with `--build-image`, use a `build-dotnet` image of 1.8.0 or newer.

**`--env`.** `--env KEY=VALUE` (repeatable) forwards an extra environment variable to the build container as `-e KEY=VALUE`, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

```bash
gol build dotnet myapp
gol build dotnet myapp --skip-validation
gol build dotnet --project-dir ./projects/myapp --project-name myapp
gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip

gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip -- --no-restore
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the .NET project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for builds |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips the `test` step.

---

### `gol build blood [name]`

Check, test, lint and build a [Blood](https://github.com/anomalyco/blood) project inside the
`build-blood` container image.

{{< alert context="warning" >}}
Blood is **pre-alpha**, releases often and keeps no backward compatibility. CI builds use the
latest Blood release, so **they are not reproducible**: a build can break, or produce a different
result, with no change in your project. Local builds can use an older release than CI does.
{{< /alert >}}

```bash
gol build blood app
gol build blood app --update-blood
gol build blood app --blood-dir ""
gol build blood app --env BLOOD_VERSION=0.0.28
gol build blood app -- --test-arg -k --test-arg parser
```

#### Projects, libraries and workspaces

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

#### Output

The program is named after the project and written to the project's own `artifacts/` directory, as
is the JUnit report, `artifacts/test-results/TEST-results.xml`. A successful build copies both to
`artifacts/projects/<name>/`. A failed build copies nothing, so look for the report of a failed test
in the project's `artifacts/test-results/`. To build more than one program from a workspace, give
each its own `--artifact-dir`: building a second program into the same directory removes the first.

The program is an x86-64 Linux binary. It needs **glibc 2.34 or newer** (Debian 12, not Alpine)
and a CPU with **AVX2**; `--env BLOOD_CPU=generic` lifts the CPU limit.

Blood has no coverage tool and `blood build` takes no version, so Golem produces **no coverage**
and does **not stamp a version** into the program.

#### Which Blood is used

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

#### Packages and lock files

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

#### Flags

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

---

### `gol build python [name]`

Build a Python project inside the `build-python` container image instead of a public upstream image. The build system is auto-detected and overridable:

- `pyproject.toml` + `uv.lock` → uv
- `pyproject.toml` `[tool.poetry]` / `poetry.lock` → Poetry
- `requirements.txt` (and no `pyproject.toml`) → pip (legacy)
- bare PEP 621 `pyproject.toml` with no lockfile → `auto` (rejected by the image, see below)

By default the build installs dependencies and runs validation: `pytest`, then the lint step. Linting defaults to Ruff (`ruff check` + `ruff format --check`); pass `--linter pylint` for the legacy `pylint` + `black --check`. No distributable is produced unless `--output` is set.

**Lockfile policy (enforced by the image).** A `pyproject.toml` project must commit a lockfile: run `uv lock` (recommended) or `poetry lock` and commit the result, or the build fails fast. `uv` installs use `uv sync --frozen` and `poetry` uses `poetry install`, so the committed lock must be current. A bare PEP 621 `pyproject.toml` with no lockfile is rejected.

**Legacy requirements.** `requirements.txt` is honored only when there is no `pyproject.toml`; a project carrying both is rejected (migrate to `uv`). The legacy `requirements` path is validation-only — `--output wheel`/`onefile` require `uv` or `poetry`.

**Python version.** The image carries one interpreter (Python 3.15) with the build tools installed for it, and `uv` does not download others. A project whose `requires-python` or `.python-version` excludes that version fails at the install step. See [`images/build-python`](https://github.com/duplicateguid/golem/blob/main/images/build-python/README.md).

**`--env`.** `--env KEY=VALUE` (repeatable) forwards an extra environment variable to the build container, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

> **Trailing `--` is named channels only, not free-form.** Unlike `go`, `java`, `dotnet`, and `pnpm`, the Python build image's entrypoint does not accept arbitrary arguments after `--`; it still hard-fails with `ERROR: Unknown parameter: <arg>` on anything it doesn't recognise. This is deliberate: a single `build.sh` invocation drives install, `pytest`, lint, wheel, and PyInstaller steps, so an unqualified argument like `-x` has no unambiguous destination. Instead, there are five explicit, repeatable named channels, each routed to one step:
>
> | Channel | Forwarded to |
> |---------|--------------|
> | `--install-arg` | `uv sync` / `poetry install` / `uv pip install` |
> | `--test-arg` | `pytest` |
> | `--lint-arg` | the linter (`ruff check` or `pylint` — not the formatter) |
> | `--wheel-arg` | `uv build` / `poetry build` |
> | `--onefile-arg` | PyInstaller |
>
> `gol build python myapp -- -x` still fails; `gol build python myapp -- --test-arg -x` works.

```bash
gol build python mytool
gol build python mytool --output onefile
gol build python mylib --output wheel
gol build python mylib --build-system poetry --skip-lint
gol build python mylib --linter pylint
gol build python mylib --pytest-marker smoke
gol build python --project-dir . --project-name mytool --output onefile
gol build python myapp --env PIP_INDEX_URL=https://internal.example.com/simple

gol build python myapp -- --test-arg -x --lint-arg --fix
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Python project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set). Must use only letters, digits, `.`, `_`, or `-` (PEP 503), and include at least one letter or digit (purely punctuation names like `.`, `..`, or `-` are rejected to prevent artifact-path traversal) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for builds |
| `--build-system` | string | *(auto-detected)* | `auto`, `uv`, `poetry`, or `requirements` |
| `--output` | string | *(none)* | Distributable to produce: `wheel` or `onefile`. Omit for validation only |
| `--linter` | string | `ruff` *(image default)* | Lint toolchain: `ruff` or `pylint`. Omit to use the image default (`ruff`) |
| `--skip-lint` | bool | `false` | Run `pytest` but skip the lint step |
| `--pytest-marker` | string | *(none)* | Pytest marker expression (`pytest -m <expr>`) to select a subset of tests. A non-matching expression stays lenient (no tests collected is treated as success) |
| `--pull-policy` / `--pull` | string | `always` | Docker pull policy (`always`, `missing`, `never`) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

**Output modes.** When `--output` is omitted the build is validation-only and the
sole artifacts are test reports under `artifacts/projects/<name>/test-results/`.
`--output wheel`/`onefile` additionally produce a distributable, and the build
fails if none is generated. The `--skip-validation` flag (inherited from `Golem
build`) skips all validation (`pytest` and lint); `--skip-lint` skips only the
lint gate.

> **Note:** When a wheel is produced, `stage-artifacts` currently just copies the
> artifact into the consuming container build context. Publishing wheels to
> Artifactory is tracked as a follow-up.

---

### `gol build pnpm [name]`

Build and validate a pnpm/Node.js frontend project. By default the build runs
inside the build image
`ghcr.io/duplicateguid/golem/build-pnpm:1-latest`, matching CI behaviour.
Use `--local` to run pnpm on the host via `mise exec` instead — useful for
inner-loop development where re-pulling the image would be slow.

The build pipeline runs these steps in order (lint and test can be skipped with
`--skip-lint` / `--skip-validation`, and a missing lint script is skipped
automatically):

1. `pnpm install` (frozen lockfile by default — see `--no-frozen-lockfile`)
2. `pnpm run <lint-script>` *(skipped automatically when the named script is absent in `package.json`, e.g. a project that has none; also skipped with `--skip-lint`)*
3. `pnpm run <build-script>`
4. `pnpm run <test-script>` (whatever `--test-script` points to; expected to emit `coverage/lcov.info` for coverage staging, e.g. via vitest, Jest, or nyc)

**Coverage staging.** After the test step, if the test script wrote
`coverage/lcov.info` it is copied into
`artifacts/projects/<name>/test-results/lcov.info`. When the project directory
is a direct child of a `projects/` directory, every relative `SF:` line in the
lcov report is rewritten from a project-directory-relative path to the
repo-root-relative `projects/<name>/...` so that a coverage tool reading the
report from the repository root can correlate it with the source files across
the whole monorepo. Projects in
other layouts, and absolute or already-prefixed `SF:` paths, are left as-is.

**No distributable staged automatically.** `gol build pnpm` does not stage
the compiled frontend bundle (e.g. `dist/`). The deployable static bundle ships
inside each service's own Dockerfile (typically a multi-stage build that copies
the compiled output into a hardened runtime image). This keeps the build
artifact in the same security context as its runtime and avoids copying built
assets across Docker build contexts. Golem does, however, copy the project's
own `artifacts/` directory into `artifacts/projects/<name>/` if the build
writes one, alongside the staged coverage report.

**pnpm version.** The image carries one pinned pnpm (major 11). A `packageManager` entry in `package.json` makes pnpm download and run that version instead. pnpm 11 also fails an install when a dependency has a build script the project has not approved (`ERR_PNPM_IGNORED_BUILDS`); approve it with `pnpm approve-builds` and commit the result. See [`images/build-pnpm`](https://github.com/duplicateguid/golem/blob/main/images/build-pnpm/README.md).

**pnpm workspaces.** Golem does not do any workspace filtering: it always
runs plain `pnpm install` and `pnpm run <script>` in the target project
directory. If your project is a package inside a pnpm workspace whose
`pnpm-lock.yaml` lives at the workspace root rather than the project root, run
with `--no-frozen-lockfile` (a frozen install requires the lockfile in the
project directory). Standalone projects with a committed project-level
`pnpm-lock.yaml` build with the frozen default.

**Pass-through args and `--env`.** Everything after a trailing `--` is forwarded
verbatim to the **build script only**, appended as `pnpm run <build-script> --
<args...>` (the pnpm-idiomatic way to pass arguments to a script). The install,
lint, and test steps never receive these arguments, because pnpm's container
invocation ends `--entrypoint sh <image> -c <sequence>` and the pass-through
args are injected inside the shell sequence at the build step only. `--env
KEY=VALUE` (repeatable) adds an environment variable to the build, appended
after Golem's own `-e` flags so an explicit override wins. Repeat the flag for
each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits
`KEY` from the host environment.

```bash
# Build a standalone frontend project
gol build pnpm web-app

# Build a package inside a pnpm workspace whose lockfile lives at the
# workspace root (no lint script - golem skips the lint step automatically)
gol build pnpm admin-ui --no-frozen-lockfile

# Build with the host pnpm (requires mise, faster for inner-loop development)
gol build pnpm web-app --local

# Use a locally tagged image during hardened-image development
gol build pnpm web-app --build-image localhost/build-pnpm:dev --pull never

# Skip only the lint step (install + build + test still run)
gol build pnpm web-app --skip-lint

# Allow an out-of-date lockfile (e.g. for a quick local smoke test)
gol build pnpm web-app --no-frozen-lockfile

# Override default script names (e.g. project uses "check" for lint and "test" for tests)
gol build pnpm web-app --lint-script check --test-script test

# Forward arguments to the build script only
gol build pnpm web -- --mode production

# Forward an environment variable to the build container
gol build pnpm web-app --env NODE_OPTIONS=--max-old-space-size=4096
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the pnpm project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | `ghcr.io/duplicateguid/golem/build-pnpm:1-latest` | Docker image for container builds. Prefix with `localhost/` for local images (e.g. `localhost/build-pnpm:dev`) |
| `--local` | bool | `false` | Run pnpm on the host via `mise exec` instead of in a container |
| `--skip-lint` | bool | `false` | Run install, build, and tests but skip the lint step |
| `--lint-script` | string | `lint` | `package.json` script name for linting |
| `--build-script` | string | `build` | `package.json` script name for the build |
| `--test-script` | string | `test:coverage` | `package.json` script name for tests (must produce `coverage/lcov.info`) |
| `--store-dir` | string | `.pnpm-store` | pnpm content-addressable store path |
| `--no-frozen-lockfile` | bool | `false` | Disable `--frozen-lockfile` on `pnpm install`. By default a frozen lockfile is required; pass this flag to allow an out-of-date lockfile |
| `--pull-policy` / `--pull` | string | `always` | Docker pull policy for the build image (`always`, `missing`, `never`) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips the `lint` and
`test` steps; only `pnpm install` and `pnpm run <build-script>` run.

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

### Build a Go Executable

```bash
gol build go myapp
```

### Build Go Locally (Skip Container)

```bash
gol build go myapp --local
```

### Build Go with a Local Image

```bash
gol build go myapp --build-image localhost/build-go:dev --pull never
```

### Build a Go Library (Skip Binary Output)

```bash
gol build go mylib --type library
```

### Build Go with Backward-Compatible Flags

```bash
gol build go --project-dir ./projects/myapp --binary-name myapp
```

### Build Go with Pass-Through Arguments

```bash
gol build go myapp -- -trimpath
```

### Build Go for Multiple Platforms

```bash
gol build go myapp --platforms linux/amd64,linux/arm64
```

### Build Go with Extra Test Arguments

```bash
gol build go myapp --test-arg -race
```

### Build a Java Project

```bash
gol build java myapp
```

### Build a Java Library Without Tests

```bash
gol build java mylib --type library --skip-validation
```

### Build a .NET Executable

```bash
gol build dotnet myapp
```

### Build a .NET Library (Pack Instead of Publish)

Ensure your `build-config.yaml` has a `pack` entry:

```bash
gol build dotnet mylib
```

### Build .NET Without Tests

```bash
gol build dotnet myapp --skip-validation
```

### Build a Blood Project

```bash
gol build blood app
```

### Build One Program of a Blood Workspace

```bash
gol build blood tools --entry cli.main
```

### Validate a Python Project (No Distributable)

```bash
gol build python mytool
```

### Build a Python Wheel

```bash
gol build python mylib --output wheel
```

### Build a Python Standalone Binary (Skip Lint)

```bash
gol build python mytool --output onefile --skip-lint
```

### Build a Python Project with a Custom Package Index

```bash
gol build python myapp --env PIP_INDEX_URL=https://internal.example.com/simple
```

### Build a pnpm Project with Pass-Through Arguments

```bash
gol build pnpm web -- --mode production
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
