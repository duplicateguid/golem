+++
title = "Python"
description = "Build systems, lock files, linting, wheels and standalone binaries."
icon = "terminal"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 150
+++

Build a Python project inside the `build-python` container image instead of a public upstream image.

## What your project needs

The build system is auto-detected and overridable:

- `pyproject.toml` + `uv.lock` → uv
- `pyproject.toml` `[tool.poetry]` / `poetry.lock` → Poetry
- `requirements.txt` (and no `pyproject.toml`) → pip (legacy)
- bare PEP 621 `pyproject.toml` with no lockfile → `auto` (rejected by the image, see below)

**Lockfile policy (enforced by the image).** A `pyproject.toml` project must commit a lockfile: run `uv lock` (recommended) or `poetry lock` and commit the result, or the build fails fast. `uv` installs use `uv sync --frozen` and `poetry` uses `poetry install`, so the committed lock must be current. A bare PEP 621 `pyproject.toml` with no lockfile is rejected.

**Legacy requirements.** `requirements.txt` is honored only when there is no `pyproject.toml`; a project carrying both is rejected (migrate to `uv`). The legacy `requirements` path is validation-only — `--output wheel`/`onefile` require `uv` or `poetry`.

**Python version.** The image carries one interpreter (Python 3.15) with the build tools installed for it, and `uv` does not download others. A project whose `requires-python` or `.python-version` excludes that version fails at the install step. See [`images/build-python`](https://github.com/duplicateguid/golem/blob/main/images/build-python/README.md).

## What the build does

By default the build installs dependencies and runs validation: `pytest`, then the lint step. Linting defaults to Ruff (`ruff check` + `ruff format --check`); pass `--linter pylint` for the legacy `pylint` + `black --check`. No distributable is produced unless `--output` is set.

## Extra arguments and `--env`

`--env KEY=VALUE` (repeatable) forwards an extra environment variable to the build container, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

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

## Output

When `--output` is omitted the build is validation-only and the
sole artifacts are test reports under `artifacts/projects/<name>/test-results/`.
`--output wheel`/`onefile` additionally produce a distributable, and the build
fails if none is generated. The `--skip-validation` flag (inherited from `Golem
build`) skips all validation (`pytest` and lint); `--skip-lint` skips only the
lint gate.

> **Note:** When a wheel is produced, `stage-artifacts` currently just copies the
> artifact into the consuming container build context. Publishing wheels to
> Artifactory is tracked as a follow-up.

## Flags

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

## Examples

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
