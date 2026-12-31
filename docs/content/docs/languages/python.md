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

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| `pyproject.toml` or `requirements.txt`, in the project directory | Always, and only one of the two | The build fails. It also fails when both are there: migrate to `uv` and remove `requirements.txt` |
| `uv.lock` or `poetry.lock`, committed | There is a `pyproject.toml` | The build fails, and asks for `uv lock` (recommended) or `poetry lock` |
| `requires-python` and `.python-version` that allow Python 3.15 | You set either one | The install step fails |
| A console script in `[project.scripts]` or `[tool.poetry.scripts]`, or a [main file](#standalone-binaries) | `--output onefile` | The build fails |
| Tests that `pytest` finds | Never | The test step passes with no tests |

You do not need to add `pytest`, `pytest-cov`, `ruff`, `pylint`, `black` or PyInstaller as dependencies: the image has them. If your lock file has one of them, the locked version is used.

**Build system.** It is auto-detected, and `--build-system` overrides it. The first match wins:

1. `uv.lock` → uv
2. `[tool.poetry]` in `pyproject.toml`, or `poetry.lock` → Poetry
3. `requirements.txt` (and no `pyproject.toml`) → pip (legacy)
4. bare PEP 621 `pyproject.toml` with no lockfile → `auto` (rejected by the image)

**Lockfile policy (enforced by the image).** `uv` installs use `uv sync --frozen` and `poetry` uses `poetry install`, so the committed lock must be current. `--build-system` does not get around the policy: `uv` still needs `uv.lock`, and `poetry` still needs `poetry.lock`.

**Legacy requirements.** The `requirements.txt` path is validation-only: `--output wheel` and `--output onefile` require `uv` or `poetry`.

**Python version.** The image carries one interpreter (Python 3.15) with the build tools installed for it, and `uv` does not download others. See [`images/build-python`](https://github.com/duplicateguid/golem/blob/main/images/build-python/README.md).

## A minimal project

```
version.yaml                  # the repository's version
projects/mytool/
├── pyproject.toml
├── uv.lock                   # written by `uv lock`
├── src/mytool/__init__.py    # empty
├── src/mytool/cli.py
└── tests/test_cli.py
```

`pyproject.toml`:

```toml
[project]
name = "mytool"
version = "0.1.0"
requires-python = ">=3.12"

[project.scripts]
mytool = "mytool.cli:main"

[build-system]
requires = ["setuptools>=77"]
build-backend = "setuptools.build_meta"
```

`src/mytool/cli.py`:

```python
def greet(name: str) -> str:
    return f"Hello, {name}!"


def main() -> None:
    print(greet("world"))
```

`tests/test_cli.py`:

```python
from mytool.cli import greet


def test_greet() -> None:
    assert greet("golem") == "Hello, golem!"
```

Run `uv lock` in the project directory, commit the result, then run `gol build python mytool` from the root of the repository. The same project builds with `--output wheel` and `--output onefile`.

## What the build does

The steps always run in this order, and the first failure stops the build:

1. **Install** the dependencies and the project, in a virtual environment that is thrown away. Development dependencies are left out when `--skip-validation` is set.
2. **Test** with `pytest`, measuring coverage.
3. **Lint** with Ruff (`ruff check` + `ruff format --check`); pass `--linter pylint` for the legacy `pylint` + `black --check`.
4. **Package**, only when `--output` is set: a wheel or a standalone binary.

### Which code is linted and measured

Coverage and the linter look at one target, the first of these directories that exists:

1. `src/<import_name>`
2. `<import_name>`
3. `src`
4. the whole project

`<import_name>` is the project name given to `gol`, not the one in `pyproject.toml`, with each `-` and `.` replaced by `_`.

The format check ignores the target and always covers the whole project, tests included, except `artifacts`, `cache`, `dist`, `build`, `.venv` and `.git`:

| Step | Covers |
|------|--------|
| Coverage | The target |
| `ruff check`, `pylint` | The target |
| `ruff format --check`, `black --check` | The whole project |

So a lint error in `tests/` goes unreported when there is a source directory, but a badly formatted test file fails the build.

## What the build changes in your project

- **`pyproject.toml`** is rewritten with the version Golem computed, when `--output` is set, and put back when the build ends, whether it passed or failed. The original is kept in `pyproject.toml.version-backup` meanwhile. Validation-only builds do not touch it.
- **`artifacts/`** receives the reports, wheels and binaries. It is not emptied between builds.
- **`.coverage`** and `__pycache__/` are written by the tests. The build backend may add its own files: setuptools leaves `*.egg-info/` and `build/`.

Add these to `.gitignore`:

```
artifacts/
build/
*.egg-info/
__pycache__/
.coverage
pyproject.toml.version-backup
```

### A leftover `pyproject.toml.version-backup`

A build that is killed cannot put `pyproject.toml` back. The next build with `--output` then stops with `Refusing to overwrite existing /app/pyproject.toml.version-backup`. The backup is your original file and `pyproject.toml` may hold the build's version, so do not just delete the backup. Compare the two, then restore it:

```bash
cd projects/mytool
diff pyproject.toml.version-backup pyproject.toml
mv pyproject.toml.version-backup pyproject.toml
```

If you have edited `pyproject.toml` since, keep your edits, set the version back, and delete the backup.

## Output

| File in `artifacts/projects/<name>/` | Written when |
|--------------------------------------|--------------|
| `test-results/junit.xml`, `test-results/coverage.xml` | The tests run |
| `*.whl` | `--output wheel` |
| `<name>` | `--output onefile` |

When `--output` is omitted the build is validation-only and the
sole artifacts are the test reports.
`--output wheel`/`onefile` additionally produce a distributable, and the build
fails if none is generated. The `--skip-validation` flag (inherited from `gol build`)
skips all validation (`pytest` and lint), and needs `--output`, since otherwise there is
nothing to do; `--skip-lint` skips only the lint gate.

Golem copies everything in the project's `artifacts/`, so wheels and binaries of earlier
builds are copied again. Delete that directory for a clean result.

> **Note:** When a wheel is produced, `stage-artifacts` currently just copies the
> artifact into the consuming container build context. Publishing wheels to
> Artifactory is tracked as a follow-up.

## Package version

With `--output`, the package gets the version of the repository, not the one in `pyproject.toml`. If `uv` or Poetry cannot write it, for example because the project declares a dynamic version, the build only logs that and goes on. `SETUPTOOLS_SCM_PRETEND_VERSION` is set to the same version, for backends that read it.

## Standalone binaries

`--output onefile` runs PyInstaller on the first entry point it finds:

1. the console script with the same name as the project, in `[project.scripts]` or `[tool.poetry.scripts]`
2. otherwise the first console script listed
3. otherwise the first of these files that exists: `<import_name>/__main__.py`, `src/<import_name>/__main__.py`, `<import_name>/main.py`, `src/<import_name>/main.py`, `main.py`, `__main__.py`

The binary is named after the project. It is a Linux binary that needs a glibc at least as new as the image's.

## Extra arguments and `--env`

`--env` behaves as it does for [every language](../../cli-reference/build/#pass-through-arguments-and---env).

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
> Each occurrence carries one argument. A channel for a step that does not run is ignored.
>
> `gol build python myapp -- -x` still fails; `gol build python myapp -- --test-arg -x` works.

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
