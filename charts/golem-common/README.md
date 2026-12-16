# golem-common

A Helm library chart with the `golem.*` named templates that the [golem-helm-build](../../containers/golem-helm-build/README.md) Semgrep rules expect charts to use. The rules also expect every Helm v3 chart with dependencies to depend on it.

## Using it

```yaml
# Chart.yaml
dependencies:
  - name: golem-common
    version: 0.1.0
    repository: oci://ghcr.io/duplicateguid/golem/charts
```

The chart is published from `main` to `oci://ghcr.io/duplicateguid/golem/charts/golem-common` at the `version:` in this directory's `Chart.yaml`; nothing stamps it from the Golem release. A version is published once and never overwritten, so a change to the chart must bump `version:` in `Chart.yaml` to reach consumers.

Values shape:

```yaml
global:
  registry: registry.example.com   # optional default registry for every image
images:
  main:                            # read by golem.imagepullpolicy.v1
    image: team/app                # required: repository path without the registry
    registry: other.example.com    # optional, overrides global.registry; a trailing slash is trimmed
    tag: "1.0.0"                   # optional string (quote it), defaults to the chart version
    digest: sha256:...             # optional, appended as @digest
    pullPolicy: IfNotPresent       # optional: Always, IfNotPresent (default) or Never
```

## Image tags

The tag is `images.<name>.tag`, else `.Chart.Version` of the consuming chart, with `+` replaced by `_` (a tag cannot contain `+`). There is deliberately no `.Values.version` fallback.

Tags must be strings. An unquoted number in a values file loses its spelling (`1.10` becomes `1.1`), so `golem.image.v1` fails and asks for quotes. Integers passed with `--set` are accepted.

## Templates

| Template | Call | Renders |
|---|---|---|
| `golem.image.v1` | `{{ include "golem.image.v1" (list $ $.Values.images.main) }}` | `[registry/]image:tag[@digest]`; fails if the image dictionary or its `image` key is missing |
| `golem.imagepullpolicy.v1` | `{{ template "golem.imagepullpolicy.v1" $ }}` | `.Values.images.main.pullPolicy`, default `IfNotPresent` |
| `golem.imagepullpolicy.v2` | `{{ include "golem.imagepullpolicy.v2" (list $ $.Values.images.sidecar) }}` | that image's `pullPolicy`, default `IfNotPresent` |

Both pull policy templates fail on a value other than `Always`, `IfNotPresent` or `Never`. Write these calls exactly as shown: the rules match their spelling. The rules also require the `chart/name` and `chart/version: {{ .Chart.Version }}` labels on every resource and `chart/name` (never `chart/version`) in selectors; the chart has no template for those.

## Tests

`task test` (in this directory) renders every template through the consumer fixture in `tests/consumer`, checks the output and the failure cases, and runs the golem-helm-build rules from this repo over the consumer's templates and rendered output. It runs in the golem-helm-build image (default `localhost/golem-helm-build:1-latest`, override with `HELM_BUILD_IMAGE=<ref>`), so neither helm nor semgrep is needed on the host.
