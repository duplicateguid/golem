package harness

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// SemverRepoVersionStub is a POSIX-sh stand-in for the semver plugin's
// `repo-version --json`. Golem delegates version resolution to that plugin,
// which is not installed in local or CI test contexts. The stand-in reproduces
// the plugin's contract from the version.yaml in the working directory so
// version-resolving commands (build, deploy, publish, ...) work.
const SemverRepoVersionStub = `#!/bin/sh
set -e
if [ "$1" != "repo-version" ]; then
  exit 0
fi
shift
file="version.yaml"
prerelease=""
while [ $# -gt 0 ]; do
  case "$1" in
    --file) shift; file="$1" ;;
    --file=*) file="${1#--file=}" ;;
    --prerelease-name) shift; prerelease="$1" ;;
    --prerelease-name=*) prerelease="${1#--prerelease-name=}" ;;
  esac
  shift
done
if [ ! -f "$file" ]; then
  echo "golem-semver: reading $file: no such file or directory" >&2
  exit 1
fi
major=$(sed -n 's/^major:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$file")
minor=$(sed -n 's/^minor:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$file")
patch=$(sed -n 's/^patch:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$file")
name=$(sed -n 's/^name:[[:space:]]*\([A-Za-z0-9._-][A-Za-z0-9._-]*\).*/\1/p' "$file")
[ -n "$major" ] || major=0
[ -n "$minor" ] || minor=0
[ -n "$patch" ] || patch=0
base="${major}.${minor}.${patch}"
if [ -n "$prerelease" ]; then
  name="$prerelease"
fi
if [ -n "$name" ]; then
  vt="${base}-${name}.1.hstub000"
  rel="false"
else
  vt="$base"
  rel="true"
fi
printf '{"version_tag":"%s","base_version":"%s","is_release":%s}\n' "$vt" "$base" "$rel"
`

// semverStubManifest is the manifest of the stand-in semver plugin.
const semverStubManifest = `apiVersion: golem.udit.ca/v2
name: semver
version: 1.0.0
golemMajor: 1
shortDescription: stand-in semver plugin
examples:
  - gol semver repo-version
command: ./bin/golem-semver
`

// semverStubDir is where the stand-in goes under a config directory.
func semverStubDir(configDir string) string {
	return filepath.Join(configDir, "plugins", "semver")
}

// InstallSemverStub installs script as the semver plugin in configDir,
// replacing any already there.
func InstallSemverStub(configDir, script string) error {
	root := semverStubDir(configDir)
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte(semverStubManifest), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, "bin", "golem-semver"), []byte(script), 0o755) //nolint:gosec // the stand-in must be executable
}

// EnsureSemverStub installs the default stand-in in configDir unless a semver
// plugin is already there.
func EnsureSemverStub(configDir string) error {
	_, err := os.Stat(filepath.Join(semverStubDir(configDir), "plugin.yaml"))
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return InstallSemverStub(configDir, SemverRepoVersionStub)
}
