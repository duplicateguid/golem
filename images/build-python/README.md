# build-python

The Python build image `gol build python` runs in
(`builder.DefaultPythonBuildImage`, `build-python:<MAJOR>-latest`).

Multi-stage on `cgr.dev/chainguard/python:latest-dev`. The base follows that
tag, without a digest (the free tier has no version tags), so each release of
the image takes the newest Python. The base supplies
Python, `uv` and `pip`. The image adds `ldd` (for PyInstaller), Poetry in its
own venv (`/opt/poetry`), and these tools in the system site-packages:
`pytest`, `pytest-cov`, `ruff`, `pylint`, `black`, `build` and `pyinstaller`.
Everything added is pinned with hashes in `requirements.txt` and
`poetry-requirements.txt`; each file's header says how to move a pin.

## Build

```sh
gol build images build-python    # localhost/build-python:<version>
```

This runs the root taskfile's `stage-artifacts-build-python` task first, which
copies `images/_shared/entrypoint.sh` into this context (the copy is
git-ignored). Publishing with
`gol publish images --registry ghcr.io/duplicateguid/golem` gives the image
its published name.

## Python version

The image has one interpreter, the base's (the newest Python; the release's
image SBOM lists the version), and `uv` is set not to download others
(`UV_PYTHON_DOWNLOADS=never`), because the tools above are installed for that
interpreter only. A project whose
`requires-python` or `.python-version` excludes it fails at install time.

## CLI contract (`build.sh`)

The project is mounted at `/app`.

| Argument | Meaning |
|---|---|
| `--commands <list>` | comma-separated `test`, `lint`, `wheel`, `onefile`, always run in that order |
| `--version <v>` | package version for `wheel` and `onefile` |
| `--name <n>` | required; lint and coverage target, binary name |
| `--build-system <s>` | `uv`, `poetry`, `requirements` or `auto` (default) |
| `--linter <l>` | `ruff` (default): `ruff check` and `ruff format --check`; `pylint`: `pylint` and `black --check` |
| `--pytest-marker <expr>` | `pytest -m <expr>` |
| `--workdir <dir>` | project directory (default `/app`) |
| `--install-arg`, `--test-arg`, `--lint-arg`, `--wheel-arg`, `--onefile-arg` | repeatable; one argument each, passed only to that step's tool |

Anything else is an error, and no argument is evaluated by a shell.

A `pyproject.toml` project must commit `uv.lock` or `poetry.lock`. A
`requirements.txt` project (no `pyproject.toml`) supports `test` and `lint`
only. Dependencies are installed into a throwaway venv that inherits the
image's tools, so a version the project locks wins over the image's.

Output goes to `/app/artifacts/`: the wheel or binary at the top, `junit.xml`
and `coverage.xml` under `test-results/`. The version is written into
`pyproject.toml` for the build and the file is restored afterwards. A `onefile`
binary links the image's glibc, so it needs a host with a glibc at least as new.

Caches default to `/app/cache`; `gol build python` points them under `/tmp`.

## Entrypoint

`/usr/bin/entrypoint.sh` is shared by the build images; see
[build-go](../build-go/README.md#entrypoint). Started as root, it drops to the
owner of `/app`, so build output belongs to the caller.

## Tests

```sh
images/_shared/tests/python-args.test.sh   # host, no container
images/build-python/tests/smoke.sh [IMAGE] # builds the golem e2e fixtures
```
