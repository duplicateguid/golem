+++
title = "release-action"
description = "Create a GitHub Release with auto-generated changelog and artifact upload."
icon = "rocket_launch"
date = "2026-04-28T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 30
+++

A composite GitHub Action that creates a GitHub Release with an auto-generated changelog from git history. Handles repository checkout and artifact downloading internally so caller workflows stay minimal.

> **Availability note (updated 2026-09-02).** The **`fail_on_no_assets` input** and
> **`asset_count` output** below landed upstream in `orion-actions` **2.2.0**. They were
> absent at **2.1.1** (`212ede89`), which the floating `v2` tag pointed at until recently;
> `v2` now points at **2.2.1**.
>
> **Availability therefore depends on the SHA your call site pins, not on the `v2` label.**
> Golem pins `release-action@2b4ae1d3 # 2.3.2` and has them. `orion-workflows` **1.6.1**
> does **not** — its `golem-publish-release` leaf still pins `212ede89`, so repositories
> that consume *that leaf* lack the guard. Check
> the SHA, not the comment beside it.

**Key features:**
- Auto-generated changelog from git history, or a caller-supplied body
- Built-in repository checkout (`fetch-depth: 0`, `clean: false` so caller-downloaded artifacts survive)
- Artifact download via glob patterns (single or multiple)
- Duplicate-tag detection (idempotent — safe to re-run)
- Pre-flight verification that at least one release asset matched, failing fast on an all-empty `files` glob (2.2.0+)
- Prerelease / draft toggling

## Inputs

| Name                      | Description                                                        | Required | Default       |
|---------------------------|--------------------------------------------------------------------|----------|---------------|
| `version_tag`             | Tag name for the release (e.g. `v2.2.0`, `1.0.0-beta.3.h1a2b3c4d`) | ✅       | —             |
| `token`                   | GitHub token with `contents: write` permission                     | ✅       | —             |
| `is_release`              | `"true"` for a full release, `"false"` for a prerelease            | ❌       | `"false"`     |
| `draft`                   | Create the release as a draft                                      | ❌       | `"false"`     |
| `files`                   | Newline-separated list of file paths to attach as release assets   | ❌       | `""`          |
| `changelog_body`          | Release-notes body used **verbatim** as the GitHub Release body (e.g. the output of a git-cliff changelog action). When non-empty, the built-in git-log note generation is skipped. When empty, notes are generated as before, so existing callers are unaffected | ❌ | `""` |
| `fail_on_no_assets`       | *(2.2.0+)* Fail the action when `files` is non-empty but no files matched any pattern. Set to `"false"` to warn only | ❌ | `"true"` |
| `checkout`                | Run `actions/checkout` with `fetch-depth: 0` and `clean: false` inside the action, so files already in the workspace (e.g. artifacts the caller downloaded before invoking the action) are preserved | ❌ | `"true"` |
| `artifact_pattern`        | Glob pattern for artifact(s) to download — see [pattern examples](#artifact-pattern-examples) | ❌ | `""` |
| `artifact_path`           | Local directory to download the artifact(s) into                   | ❌       | `./artifacts` |
| `artifact_merge_multiple` | Flatten all matched artifacts into a single directory              | ❌       | `"true"`      |
| `replace_prerelease`      | Delete existing pre-releases for the same base version before creating the new release | ❌ | `"true"` |

The pinned 2.2.1 action accepts eight-character SHA suffixes without a parser
change: [prerelease cleanup](https://github.com/duplicateguid/orion-actions/blob/955e6c8305ba4b2b493fd25fc055e757dd41de8f/actions/release-action/action.yml#L144-L166)
matches the base-version prefix, not the SHA width, and publication forwards
`version_tag` unchanged. It neither enforces nor normalizes SHA length; the
[pinned Mintaka limitation](../../../configuration/versioning/#sha-width-limitation)
still applies to the version supplied by Golem.

### Artifact pattern examples

The `artifact_pattern` input is passed directly to [`actions/download-artifact`](https://github.com/actions/download-artifact)'s `pattern` parameter:

| Pattern                       | Matches                                            |
|-------------------------------|----------------------------------------------------|
| `gol`                      | Exactly the artifact named **golem**              |
| `build-*`                     | All artifacts starting with **build-**             |
| `{cli-linux,cli-darwin}`      | Exactly **cli-linux** and **cli-darwin**            |
| `*`                           | All artifacts in the workflow run                   |

When `artifact_merge_multiple` is `"true"` (default), files from all matched artifacts are flattened into `artifact_path`. Set to `"false"` to create a subdirectory per artifact name.

## Outputs

| Name          | Description                                                 |
|---------------|-------------------------------------------------------------|
| `release_url` | URL of the created release (empty if skipped)               |
| `skipped`     | `"true"` if the tag already existed and release was skipped |
| `asset_count` | *(2.2.0+)* Number of files matched by the `files` patterns. `0` when `files` is empty. Empty string when the tag already existed and the release was skipped (`skipped="true"`), because the verification step does not run |

## Permissions

The calling workflow (or job) must grant:

```yaml
permissions:
  contents: write
```

## Usage

### 1. Minimal — single artifact

The action checks out the repo, downloads the artifact, and creates the release:

```yaml
jobs:
  release:
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - name: Publish Release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          artifact_pattern: my-binary
          artifact_path: ./artifacts
          files: ./artifacts/my-binary
          token: ${{ github.token }}
```

### 2. Multiple artifacts with glob pattern

```yaml
      - name: Publish Release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          artifact_pattern: "{cli-linux,cli-darwin,checksums}"
          artifact_path: ./artifacts
          token: ${{ github.token }}
          files: |
            ./artifacts/cli-linux
            ./artifacts/cli-darwin
            ./artifacts/checksums.txt
```

### 3. Wildcard — download all `build-*` artifacts

```yaml
      - name: Publish Release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          artifact_pattern: "build-*"
          artifact_path: ./dist
          token: ${{ github.token }}
          files: |
            ./dist/*
```

### 4. No artifact download — files prepared externally

If artifacts are already on disk (e.g. built in the same job), skip the download:

```yaml
      - name: Publish Release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          files: ./build/output/my-app
          token: ${{ github.token }}
```

### 5. Caller-managed checkout (recommended when downloading artifacts)

This is the **recommended** pattern for any caller that downloads artifacts before invoking the action — not merely an optimization to avoid a redundant clone. See [Workspace-ordering constraint](#workspace-ordering-constraint) below for why: a composite action's internal checkout runs *inside your job*, and if your workflow downloads artifacts first and then lets the action check out the repo, the action's checkout can wipe those artifacts. Doing your own checkout first and passing `checkout: "false"` sidesteps the issue entirely, regardless of the action's internal `clean` setting:

```yaml
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0

      - name: Publish Release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          checkout: "false"
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          artifact_pattern: my-binary
          artifact_path: ./artifacts
          files: ./artifacts/my-binary
          token: ${{ github.token }}
```

### 6. Using outputs

```yaml
      - name: Publish Release
        id: release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          artifact_pattern: my-binary
          artifact_path: ./artifacts
          files: ./artifacts/my-binary
          token: ${{ github.token }}

      - name: Print result
        run: |
          if [ "${{ steps.release.outputs.skipped }}" = "true" ]; then
            echo "Release was skipped (tag already exists)"
          else
            echo "Release created: ${{ steps.release.outputs.release_url }}"
          fi
```

### 7. Full end-to-end example (Golem)

Typical pattern for Golem repositories — load version info from an upstream job, then let the action handle everything else:

```yaml
jobs:
  release:
    needs: build
    if: github.ref == 'refs/heads/master' && github.event_name == 'push'
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - name: Download version artifact
        uses: actions/download-artifact@v4
        with:
          name: version-info

      - name: Load version info
        run: cat version.env >> $GITHUB_ENV

      - name: Publish Release
        uses: duplicateguid/orion-actions/actions/release-action@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          version_tag: ${{ env.VERSION_TAG }}
          is_release: ${{ env.IS_RELEASE }}
          artifact_pattern: golem
          artifact_path: ./artifacts/go
          files: ./artifacts/go/golem
          token: ${{ github.token }}
```

## How It Works

1. **Checkout** (optional) — checks out the exact commit (`github.sha`) with `fetch-depth: 0` and `clean: false`. Skipped when `checkout` is `"false"`. `clean: false` is deliberate: `actions/checkout` defaults to `clean: true`, which wipes the entire workspace, including any artifacts the *caller* downloaded before invoking this action. See [Workspace-ordering constraint](#workspace-ordering-constraint) below.
2. **Artifact download** (optional) — downloads artifact(s) matching `artifact_pattern`. Skipped when the pattern is empty.
3. **Tag check** — verifies whether the tag already exists. If it does, the release is skipped with a warning and `skipped=true` is set.
4. **Pre-release cleanup** — when `replace_prerelease` is `"true"`, deletes any existing GitHub pre-releases whose tag matches the same base version. Both the GitHub Release and the remote git tag are removed. Failures are logged as warnings but do not block the release.
5. **Changelog generation** — when `changelog_body` is non-empty, that text is used verbatim as the release body and this step is skipped. Otherwise the action finds the previous tag via the GitHub API and builds a changelog from `git log --no-merges`, falling back to the last 10 commits if no previous release exists.
6. **Asset verification** *(2.2.0+)* — counts how many files the `files` glob patterns actually matched on disk and sets the `asset_count` output. Blank and whitespace-only pattern lines are ignored. When `files` is empty the step still runs and reports `asset_count=0`. If `files` is non-empty but nothing at all matched, the step fails when `fail_on_no_assets` is `"true"` (the default) and warns otherwise. See [Why `fail_on_unmatched_files` stays `false`](#why-fail_on_unmatched_files-stays-false) below for how this differs from a per-pattern check.
7. **Release creation** — delegates to [`softprops/action-gh-release`](https://github.com/softprops/action-gh-release) (SHA-pinned) to create the tag and release, using `target_commitish: ${{ github.sha }}` to ensure the tag lands on the exact triggering commit.
8. **Summary** — emits a `::notice::` annotation with the release URL and sets the `release_url` output.

### Workspace-ordering constraint

A composite action's internal checkout step runs in the *same job workspace* as the calling workflow, not in isolation. That means if a caller downloads build artifacts and then invokes this action with its default `checkout: "true"`, the action's checkout executes **after** those downloads and can wipe them — this is exactly what happened in an earlier incident, where thirteen consecutive releases shipped with no assets attached because `fail_on_unmatched_files: false` kept the job green.

This is non-obvious because nothing in the calling workflow's YAML suggests that invoking a "just create the release" action could delete files the workflow itself just downloaded — the checkout is an implementation detail hidden inside the composite action. Two mitigations exist:

- **`clean: false`** (now the default inside this action) means the action's own checkout no longer wipes the workspace, even when `checkout: "true"`.
- **Caller-managed checkout** (preferred — see [usage example 5](#5-caller-managed-checkout-recommended-when-downloading-artifacts)): the calling workflow performs its own checkout *first*, then downloads artifacts, then invokes this action with `checkout: "false"`. This is the more robust option because it doesn't depend on this action's internal `clean` setting at all.

### Why `fail_on_unmatched_files` stays `false`

The `Create GitHub Release` step keeps `fail_on_unmatched_files: false` (via `softprops/action-gh-release`) **deliberately** — this is the single most important sentence on this page. Failing on a *partially* unmatched glob is not desired: Golem's own release legitimately globs patterns like `./artifacts/gol.exe`, which is expected to be absent on Linux-only builds. Setting `fail_on_unmatched_files: true` would break every Linux-only release the moment one pattern in a multi-line `files` list didn't match, even though the release has plenty of other valid assets attached.

The new **asset verification** step (step 6 above) covers the failure mode that actually mattered in that incident — *nothing at all* matched — without reintroducing that regression. It fails only when the total count across all patterns is zero. Do not "fix" this by flipping `fail_on_unmatched_files` to `true`; that solves a different, narrower problem and creates a new outage.

**On a call site pinned before 2.2.0, neither half of this protection is live:** `fail_on_unmatched_files` is `false` (correctly) *and* there is no total-count check behind it. That combination is precisely the configuration of that incident.

## Notes

- When `artifact_pattern` is empty (default), the download step is skipped.
- The `files` input supports multiple newline-separated paths and glob patterns (e.g. `./dist/*`).
- When `is_release` is `"false"`, the GitHub Release is marked as a **prerelease**.
- Set `checkout: "false"` when the caller already performs a checkout — see [Workspace-ordering constraint](#workspace-ordering-constraint) for why this is preferred over relying on `clean: false`.
- When `replace_prerelease` is `"true"` (default), at most one pre-release per base version will exist. Set to `"false"` to keep all pre-releases.
- When `changelog_body` is non-empty it is used verbatim as the release body and the built-in git-log notes are skipped.
- *(2.2.0+)* An empty-asset release **fails by default**: if `files` is non-empty but no pattern matches any file, the action errors out with `asset_count=0` instead of silently publishing a release with nothing attached. Set `fail_on_no_assets: "false"` for warn-only behaviour. Callers pinned before 2.2.0 do not get this — see the note at the top of this page.
