+++
title = "Troubleshooting"
description = "Common issues and solutions when using Golem."
icon = "help"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-11-15T00:00:00+00:00"
draft = false
toc = true
weight = 600
+++

## Installation Issues

### "Command not found: gol"

**Cause:** Golem binary not in PATH or not executable.

```bash
# Check if golem exists
which gol

# If missing, reinstall (requires authenticated gh CLI)
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/

# Verify
gol version
```

### "Syntax error: newline unexpected" when running gol

**Cause:** The repository requires GitHub Enterprise SSO authentication. An unauthenticated `curl` download is silently redirected to the SSO login page (~39 KB of HTML) instead of the binary. The shell then fails when trying to execute that HTML file.

**Resolution:** Use the GitHub CLI (`gh`) which handles SSO authentication automatically:

```bash
# Remove the bad file
sudo rm /usr/local/bin/gol

# Re-download with authentication
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/

# Verify it's a real binary
file /usr/local/bin/gol
# Expected: ELF 64-bit LSB executable, x86-64, ...

gol version
```

**Prerequisite:** `gh` must be installed and authenticated to your GitHub account with SSO access to the `duplicateguid` org. Run `gh auth login` if needed.

### "received an HTML page instead of release asset"

**Cause:** `gh` downloaded a web page, usually GitHub's sign-in page, instead of the plugin tarball. This means `gh` is not authenticated for the plugin's repository, or its token has no SSO access to that organization. Nothing is extracted or executed.

**Resolution:**

```bash
gh auth status                 # must list the host and an SSO-authorized token
gh auth login                  # if not logged in
gh auth refresh                # if the token is not authorized for the org
gol plugin install tools
```


### "sudo password required but no TTY is available"

**Cause:** Golem needed local privileges during a non-interactive run, such as replacing the installed binary during `gol update`, but sudo could not prompt for a password.

**Resolution:** Prime sudo credentials before the automated command, or opt out and manage permissions yourself:

```bash
sudo -v
gol update

# Or, if the environment already has the needed permissions:
gol --no-sudo update
```

You can also set `use-sudo: false` in `config.yaml` for a persistent opt-out.

### "Command not found: task"

**Cause:** Task runner not installed. Required for `gol build` and development.
When Golem itself runs `task` and cannot find it, the error ends with the same
install hint the preflight prints (`gol plugin install tools && gol tools install task`,
or a manual download of the release archive to extract onto your `PATH`). Any of
these also works:

```bash
# Linux
sudo snap install task --classic

# macOS
brew install go-task

# Windows (PowerShell)
winget install Task.Task
```

---

## Docker Issues

### "docker not found on PATH" or "docker daemon unreachable"

**Cause:** The preflight does not check Docker. A command that needs it reports
the problem when the `docker` call fails, naming the command:

```text
docker not found on PATH: `gol build go` needs it; install it yourself, golem never installs it: https://docs.docker.com/engine/install/ (Docker Engine) or https://docs.docker.com/desktop/ (Docker Desktop)
```

```text
docker daemon unreachable: `gol build go` needs it; start Docker Engine or Docker Desktop and check DOCKER_HOST (...)
```

The second message appears when `docker` ran and failed and `docker version`
also fails: no Docker Engine, Docker Desktop not started, or a misconfigured
`DOCKER_HOST`. A Docker step that runs inside a Taskfile reports Task's and
Docker's own output instead.

Golem does not wait for a daemon to start. A CI runner whose daemon is a
sidecar (for example DinD on ARC) must wait for `docker version` to succeed
before it runs Golem.

### "Cannot connect to Docker daemon"

**Cause:** Docker not running or permission issues.

```bash
# Start Docker service
sudo systemctl start docker

# Check Docker is running
docker info

# If permission denied, add user to docker group
sudo usermod -aG docker $USER
# Then log out and back in
```

### "network host is not supported on this platform"

**Cause:** Running on macOS or Windows where `--network host` doesn't work.

Options:
1. Use Docker Desktop's default networking
2. Run in a Linux VM

### "Permission denied" in container

**Cause:** File ownership mismatch between host and container.

```bash
# Reset permissions
chmod -R 755 .
git checkout -- .
```

---

## Tool Version / PATH Issues

### "preflight: N required tools missing" or "outside the supported range"

**Cause:** Golem checks the [required tools](../ci-cd/mandatory-tool-preflight/)
a command needs against a minimum supported version (for example
`syft >=1.46.0`; there is no upper bound). Golem
never installs tools, so a tool that is not on `PATH`, or reports a version
below its minimum, is reported instead:

```text
⚠️  preflight: 1 required tool missing:
    • syft (supported: >=1.46.0)
    → gol plugin install tools && gol tools install syft
      or download manually: gh release download v1.46.0 --repo anchore/syft --pattern 'syft_1.46.0_linux_amd64.tar.gz' (then extract `syft` onto your PATH)
```

**Resolution:** run one of the commands the warning prints. The plugin line
installs the tool. It is safe to run when the `tools` plugin is already
installed. The "download manually" line only fetches the release archive
of the minimum supported version, so finish by extracting it under the tool's
name onto your `PATH`, as its note in parentheses says. Locally the command
still runs, but no success stamp is written, so the warning repeats on every
command until the tool is fixed. In CI the same finding is a hard failure: bake
the tool into the runner image rather than installing it in the job. See
[Mandatory tool preflight](../ci-cd/mandatory-tool-preflight/).

### "helm not found on PATH" (or kubectl, gh, hauler)

**Cause:** Only some commands need these tools, so the preflight does not check
them. The command that needs one reports it when the call fails:

```text
helm not found on PATH: `gol deploy chart` needs it; install it with `gol tools install helm` (needs the tools plugin: `gol plugin install tools`)
```

**Resolution:** run the commands the message names, or install the tool any
other way that puts it on your `PATH`. Install `gh` from
<https://cli.github.com/> first: `gol plugin install` and `gol update`
download with it, so it must be there before the `tools` plugin is. `Golem
update` needs `gh` 2.66.0 or later to verify a release.

### "Golem used a different tool version than `which` reports"

**Cause:** Golem runs whichever copy of a tool resolves **first on `PATH`** —
the same rule your shell uses — so normally the two agree. They differ when
your interactive shell and the process that launched Golem have different
`PATH`s.

**Resolution:** run `gol preflight`. For every required tool it prints the
resolved path, the version that file reports, the supported range, and every
other copy later on `PATH` that it shadows:

```text
  syft     1.48.0        >=1.46.0  /usr/local/bin/syft         (in range)
    ⚠ syft also on PATH (shadowed by /usr/local/bin/syft): /usr/bin/syft
```

Reorder `PATH` if the copy you want is the shadowed one.

---

## Build Issues

### "task: Task 'build-projects' not found"

**Cause:** Taskfile not generated or missing the expected task.

```bash
# Regenerate taskfile
gol generate all

# Check available tasks
task --list
```

### Container image build fails

**Cause:** Missing staged artifacts or Dockerfile issues.

If `gol generate all` was run with containers present, a `stage-artifacts` task is
generated automatically (as a no-op stub when no project dependencies are
detected). If your taskfile is missing `stage-artifacts`, re-run `gol generate all`
to generate it.

```bash
# Ensure artifacts are staged
task stage-artifacts

# Retry build
gol build images
```

When building a specific named image (e.g. `gol build images team/base/go`), the CLI invokes a per-image staging task named `stage-artifacts-<sanitized-name>` instead of the global `stage-artifacts` task. Slashes in the image name are replaced with dashes, so `team/base/go` becomes `stage-artifacts-team-base-go`. Two container directories that flatten to the same name (for example `a/b` and `a-b`) are rejected by `gol generate`; see [Container directory names](../cli-reference/generate/#container-directory-names). If you see an error like `task: Task 'stage-artifacts-team-base-go' not found`, re-run `gol generate all` to regenerate the per-image staging tasks.

```bash
# Error: task: Task 'stage-artifacts-team-base-go' not found
# Fix: regenerate tasks
gol generate all

# Retry
gol build images team/base/go
```

---

## Version Issues

### "the semver plugin is not installed"

**Cause:** Versions come from the `semver` plugin, and it is missing or
disabled in the config directory Golem is using.

**Resolution:** run `gol plugin install semver` (or `gol plugin enable semver`).

### "VERSION_TAG shows 0.0.0"

**Cause:** `version.yaml` is missing or has all zeros.

```bash
cat > version.yaml << EOF
major: 1
minor: 0
patch: 0
EOF

gol repo-version
```

### "IS_RELEASE is always false"

**Cause:** The `name` field is present in `version.yaml`.

Remove the `name` property from `version.yaml` to produce a release build:

```yaml
# Prerelease (IS_RELEASE=false)
major: 1
minor: 0
patch: 0
name: alpha

# Release (IS_RELEASE=true) — remove the name field
major: 1
minor: 0
patch: 0
```

---

## Validation Issues

### Helm chart validation fails

```bash
# Validate chart manually
helm lint helm-charts/my-chart

# Check Chart.yaml exists
cat helm-charts/my-chart/Chart.yaml

# Verify templates render
helm template helm-charts/my-chart
```

If the output ends in a Semgrep error, a rule of severity ERROR matched. The finding names the rule, file and line, and
is also written to `artifacts/semgrep/`. See
[`gol validate charts`](../cli-reference/validate/#gol-validate-charts).

### Security scan takes too long

```bash
# Scan is filesystem-based; exclude large directories
echo "vendor/" >> .trivyignore
echo "node_modules/" >> .trivyignore
```

---

## CI/CD Issues

### "gol: not found" in CI

**Cause:** Golem not installed in CI environment.

```yaml
- name: Install Golem
  run: |
    gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
    chmod +x gol
    sudo mv gol /usr/local/bin/
  env:
    GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

### "Cannot push to registry"

**Cause:** Missing or incorrect registry credentials.

```bash
# Test locally
docker login your-registry.com

# Ensure credentials are available
export CI_ARTIFACTORY_USR=your-user
export CI_ARTIFACTORY_PAT=your-token
gol publish images --registry your-registry.com

# In GitHub Actions: Settings > Secrets and variables > Actions
```

## AI-Powered Error Analysis

Golem offers on-demand AI-powered error analysis in **timeline mode** (`--timeline`). After a step fails, pressing `e` streams a focused diagnosis that includes:

- **Error/warning summary** — key failures extracted from the logs
- **Root cause analysis** — likely underlying causes
- **Suggested fixes** — actionable steps to resolve each issue
- **Preventative measures** — how to avoid similar issues in the future

The failed step's output is saved to `logs/<step-name>-failure.log` and passed to the Copilot CLI. This keeps the analysis focused on the relevant error rather than the full pipeline log, which can be thousands of lines long.

### Configuration

| Field | Description |
|-------|-------------|
| [`ai-model`](../configuration/config-yaml/#fields) | AI model used for analysis (default: `claude-sonnet-4.6`). Any model supported by the GitHub Copilot CLI can be specified. |

---

## Getting More Help

```bash
# Enable verbose logging (shows exact commands being executed)
gol build --verbose

# Check specific command help
gol deploy --help
```

### Report Issues

1. Check existing issues: [github.com/duplicateguid/golem/issues](https://github.com/duplicateguid/golem/issues)
2. Create a new issue with:
   - Golem version (`gol version`)
   - Operating system
   - Docker version (`docker --version`)
   - Full error message
   - Relevant configuration files
