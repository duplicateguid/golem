# golem-helm-build Container

## Overview

The `golem-helm-build` container is a CI/CD utility image designed to automate the validation, linting, packaging, and testing of Helm charts in a repository. It is intended for use in build pipelines and local development to ensure that all Helm charts meet quality, security, and compliance standards before deployment.

The container runs as `root` inside the container so that it can read bind-mounted repositories regardless of host UID. `HOME` is set to `/tmp` inside the container so that tool caches (Helm, Semgrep, Git) work for any UID. When invoked via the Golem CLI, the container is run as the host user (via `docker run -u`) to ensure that artifact files are owned by the caller.

## Image Composition

The Dockerfile is a multi-stage build on public upstreams only, so it builds with no registry credentials. Every
`FROM` is pinned by its multi-arch index digest; to take an upstream update, bump the digest together with the tag.

| Tool | Source |
| --- | --- |
| Final stage | `cgr.dev/chainguard/wolfi-base`, plus `bash`, `git`, `jq`, `yq` and Python from Wolfi packages |
| `helm` | copied from `cgr.dev/chainguard/helm` |
| `kubectl` | copied from `cgr.dev/chainguard/kubectl` |
| `kubeconform` | copied from the upstream `ghcr.io/yannh/kubeconform` image |
| `task` | downloaded from its GitHub release in a builder stage and checked against the sha256 pinned in the Dockerfile (`TASK_VERSION` follows `go-task/task` in the toolchain manifest) |
| `semgrep` | installed with pip from the hash-pinned `semgrep.lock` (`--require-hashes --no-deps`; bumped by hand with the command in the Dockerfile) into `/opt/semgrep` in a `cgr.dev/chainguard/python:latest-dev` stage, with only `semgrep` linked onto `PATH`; `PYTHON_VERSION` in the final stage must match that stage's Python minor version |

The build runs the Semgrep rule tests and the chart smoke test (`tests/charts/smoke.sh`), so a broken image fails to build.

## What This Container Does

- **Validates** all Helm charts using static analysis tools (e.g., Semgrep, kubeconform).
- **Lints** charts and their subcharts, ensuring best practices and Helm conventions are followed.
- **Packages** Helm charts for distribution.
- **Runs tests** on packaged charts.
- **Surfaces and reports** on issues such as:
  - Missing or invalid metadata
  - Security and compliance violations (via Semgrep rules)
  - Helm linting errors (Helm chart schema validation errors)
  - Dependency issues
  - Kubernetes resource schema issues

### Key Features

- **Modular Semgrep Rules**: Organized into logical groups (`helm/`, `k8s/`, `general/`) for targeted validation
- **DRY Task Architecture**: Reusable `semgrep-scan` task eliminates code duplication
- **Conditional Schema Processing**: Automatically skips schema preparation when `values.yaml` or `values.schema.yaml` are missing
- **Flexible Severity Handling**: Supports different severity levels (INFO, WARNING, ERROR) with appropriate exit behavior
- **Comprehensive Output**: Generates both JSON and SARIF format reports for integration with various tools

## How to Use

This container is typically run as part of a CI/CD pipeline, but can also be used locally. 

### Basic Usage

```bash
docker run --rm \
  --mount type=bind,src=$(pwd),dst=/app/repo \
  -e SEMVER="1.2.3" \
  golem-helm-build:latest build
```

### Verbose Output

For detailed debugging and development, enable verbose output:

```bash
docker run --rm \
  --mount type=bind,src=$(pwd),dst=/app/repo \
  -e SEMVER="1.2.3" \
  -e VERBOSE=1 \
  golem-helm-build:latest build
```

### Running Individual Tasks

You can also run specific validation tasks:

```bash
# Run only validation (pre-flight checks)
docker run --rm \
  --mount type=bind,src=$(pwd),dst=/app/repo \
  -e VERBOSE=1 \
  golem-helm-build:latest validate

# Run only packaging
docker run --rm \
  --mount type=bind,src=$(pwd),dst=/app/repo \
  -e SEMVER="1.2.3" \
  golem-helm-build:latest package
```

### Environment Variables

- **`SEMVER`** (required for build/package): The desired chart version
- **`HELM_CHARTS_DIR`** (optional, default `helm-charts`): The directory of the repository that holds the charts. `gol` sets it when the repository's `.golem.yaml` moves them
- **`VERBOSE`** (optional): Set to `1` or any non-empty value to enable verbose output from Semgrep and other tools
- **`WORKSPACE`** (internal): Automatically set to `repo` (the mounted repository path)
- **`SEMGREP_SEND_METRICS`** (baked into the image, `off`): Disables Semgrep metrics so a scan never tries to reach `semgrep.dev`
- **`SEMGREP_ENABLE_VERSION_CHECK`** (baked into the image, `0`): Disables Semgrep's "is there a newer version" check. Without egress that check waits on a DNS/connect timeout (~100s observed) after the scan has already finished

The image is meant to run offline for scanning, so `semgrep-scan` also always passes `--metrics=off --disable-version-check`.

## Problems Detected and Reported

### Static Analysis (Semgrep Rules)

The container uses organized Semgrep rules categorized by scope:

- **`helm/` rules**: Chart-specific validations
  - Helm v3 compatibility checks
  - Template syntax and best practices
  - Chart metadata validation, including a missing `dependencies` list (library charts are exempt)
  - Hardcoded namespace detection
  - Invalid image/version templates: images must use `golem.image.v1`, pull policies `golem.imagepullpolicy.v1`/`v2` or `.Values.images.<name>.pullPolicy`. The image rule checks `image:` keys at the start of a line (optionally as a list item) or in a flow mapping (after `{` or `,`), with the value on the same line or indented on the next one, so comments and keys such as `example.com/image` are not flagged. A next line starting with `{{-` is not treated as the value
  - Missing `golem-common` dependency: these `golem.*` templates come from the `golem-common` library chart in [`helm-charts/golem-common`](../../helm-charts/golem-common/README.md), published as an OCI chart (`repository: oci://ghcr.io/duplicateguid/golem/charts`)

- **`k8s/` rules**: Kubernetes resource validations
  - Resource metadata requirements
  - Selector and label consistency
  - Service configuration issues
  - Deployment best practices
  - Security settings, reported as warnings: privileged containers, privilege escalation, shared host namespaces, mounted runtime sockets, disabled seccomp or TLS verification, and wildcard cluster roles

- **`general/` rules**: Repository-wide checks
  - Dependency version management
  - Build tool configuration
  - General security patterns

### Validation Phases

1. **Pre-processing**:
   - Conditional processing of `values.schema.yaml` to generate `values.schema.json`
     - Converts valid YAML schema to JSON format, if both `values.yaml` and `values.schema.yaml` are present in chart directory
     - Embeds definitions from `definitions.json` into the generated JSON schema, referencing them directly
     - Performs this processing on base charts as well as subcharts, ensuring all available schemas are prepared
     - JSON format is used as the standard for defining values schemas for Helm charts, while YAML sources are converted to JSON during pre-processing

   **Example**:
   
   YAML Source:
   ```yaml
     title: 'Example Schema'
     description: "Example Schema"
     type: object
     properties:
       exampleProperty:
         $ref: "base_schema-1.0.json#/definitions/resources"
   ```
   JSON Result:
   ```json
     {
       "title": "Example Schema",
       "description": "Example Schema",
       "type": "object",
       "properties": {
         "exampleProperty": {
           "$ref": "#/definitions/resources"
         }
       },
       "definitions": {
         "resources": {
           "title": "Example Resource Definition",
           "description": "Example Definition for a Resource",
           "type": "object",
           ..etc
         }
       }
     }
   ```

2. **Pre-flight Analysis**:
   - Helm template static analysis (INFO/WARNING/ERROR severities)
   - General repository checks (any finding fails; the only rule is ERROR)

3. **Chart Linting & Dependency Resolution**: 
   - Dependency preparation (`deps.sh`) for every chart and subchart: removes leftover `tmpcharts*` working directories and sets aside the existing archives of declared dependencies in a temporary backup outside the chart, then runs `helm dependency update`. If any update fails, the newly downloaded archives are removed and the set-aside archives are restored, so a failed run never loses valid archives from the checkout; the backup is deleted only after the parent chart's update succeeds. Vendored archives that are not declared dependencies are left untouched
   - Helm lint validation for standalone charts and individual subcharts
   - For parent charts with embedded subcharts, parent-level `helm lint` is skipped (because Helm rejects undeclared `charts/` entries); the parent is instead validated via `helm template` rendering
   - Template rendering checks (`helm template --include-crds`), skipped for library charts (`type: library` in `Chart.yaml`) because Helm cannot template them; they are still linted and scanned

4. **Kubernetes Resource Analysis**:
   - K8s-specific Semgrep rules (INFO/WARNING/ERROR severities)
   - Kubeconform schema validation on templated resources

5. **Post-processing** (runs whether validation passed or failed):
   - Path normalization in output files
   - Artifact cleanup and organization

### What Fails `validate`

- An ERROR finding of the `helm/`, `k8s/` or `general/` rules. INFO and WARNING findings are printed and do not fail.
  Semgrep labels the findings it prints "Blocking", including those that do not fail `validate`.
  The scans run in the order above and the first failing one stops the run, so later phases may still have findings.
- A failing dependency update, `helm lint`, `helm template` or `kubeconform`.

The `k8s/` rules check everything `helm template` renders, **including the subcharts a chart depends on**, so a
third-party dependency whose resources lack the required labels fails validation too.

Semgrep applies the `.semgrepignore` at the root of a git checkout to every scan, and its built-in ignore list (which
includes `tests/`, so also `templates/tests/`) when there is none. An entry that covers `artifacts/` also hides the
rendered output, which lives under `artifacts/charts/templated/`: the `k8s/` rules then scan no files and pass.

### Output and Reporting

All results are output to the `artifacts/` directory:

- **JSON Reports**: Machine-readable validation results
- **SARIF Reports**: Static analysis results for IDE/CI integration  
  - `artifacts/semgrep/semgrep-{helm,k8s,general}-results.json` and `.../semgrep-{helm,k8s,general}.sarif` hold the
    findings of the failing (ERROR) scans; INFO and WARNING findings are only printed
- **Chart Packages**: Ready-to-deploy `.tgz` files

**Note**: Custom Resources (CRs) are not validated by Kubeconform unless connected to a Kubernetes cluster with the appropriate CRDs installed.

## Onboarding for Developers

### Prerequisites
- Docker
- Taskfile (`winget install Task.Task`)
- Familiarity with Helm and Kubernetes
- (Optional) GNU Make or Taskfile for local automation

### Getting Started
1. **Clone the repository** and navigate to the `images/golem-helm-build` directory.
2. **Build the container locally:**
   ```bash
   task build -f
   ```
3. **Run the container** with your repo mounted as shown above.
4. **Review the `taskfile.yml`** to understand available tasks and their dependencies.
5. **Semgrep rules** are organized in `semgrep-rules/` by category:
   - `helm/` - Helm chart specific rules
   - `k8s/` - Kubernetes resource rules  
   - `general/` - Repository-wide rules
6. **Tests** for Semgrep rules are in `tests/` (mirroring the rule structure). When a rule names a `golem.*` template, keep it in step with `helm-charts/golem-common`, whose `task test` checks a consumer chart against these rules.
7. **Scripts** such as `lint.sh` can be modified to adjust linting logic. `deps.sh` prepares dependencies, `package.sh` stamps subchart versions and packages (restoring `Chart.yaml` files on every path), and `common.sh` holds shared helpers.
8. **Smoke test** `tests/charts/smoke.sh` runs against the offline fixture in `tests/charts/fixture-repo/` during the image build. It builds without a prior validate, validates repeatedly (including with leftover `tmpcharts-*` directories), checks that a failing package leaves `Chart.yaml` files untouched, and checks that each repo in `tests/charts/known-bad/` fails `validate` with exactly its one ERROR finding.

### Local Development

For local testing and development, use verbose mode to see detailed output:

```bash
# Build with verbose output
VERBOSE=1 task build

# Run validation only with verbose output  
docker run --rm \
  --mount type=bind,src=$(pwd),dst=/app/repo \
  -e VERBOSE=1 \
  golem-helm-build:latest validate
```

### Task Architecture

The `taskfile.yml` uses a modular approach:

- **`semgrep-scan`**: Reusable task for running Semgrep with configurable options (always runs with `--metrics=off --disable-version-check`). Its optional variables (`SEVERITIES`, `SARIF_OUTPUT`, `JSON_OUTPUT`, `EXTRA_FLAGS`) deliberately have no task-level `vars:` defaults, which go-task would rank above the caller's values
- **`process_chart_schemas`**: Converts `values.schema.yaml` to `values.schema.json` for a chart and its subcharts
- **`prepare_dependencies`**: Cleans leftover `tmpcharts*` directories and sets aside declared-dependency archives (restored if any update fails), then runs `helm dependency update`
- **`validate_chart`**: Per-chart validation (dependency preparation, lint, template)
- **`preflight`** (alias `validate`): Orchestrates all validation phases with appropriate severity handling
- **`package_chart`**: Self-sufficient packaging (schemas, dependencies, version stamping, `helm package`)
- **`build`**: Packages every chart via `package_chart`. It does not require `validate` to have run, so `gol build charts --skip-validation` yields complete packages

Key improvements:
- DRY principle applied to eliminate code duplication
- Conditional logic skips unnecessary steps (e.g., schema prep when files are missing)
- Severity-based execution (INFO/WARNING don't fail the build, ERROR does)
- Comprehensive output in both JSON and SARIF formats

### Contributing
- Please follow the existing code and directory structure.
- Add new validation or linting logic as separate scripts or tasks.
- Update documentation and tests when making changes.
- Use the `semgrep-scan` task for any new Semgrep-based validations to maintain consistency.
- When adding new Semgrep rules, place them in the appropriate category (`helm/`, `k8s/`, or `general/`).
- Include corresponding test files in the `tests/` directory.

## Before submitting a PR:
- Build the image locally with `task build -f`
- Test with verbose output: `VERBOSE=1 task build`
- Run the golem-helm-build container against several chart repos to ensure that any changes do not break existing functionality or introduce new issues
- Verify that new Semgrep rules work correctly with Helm templating (use `language: generic` and regex patterns for template compatibility)

### Support
For questions or issues, please contact the maintainers.
