package cmd

import (
	"os"
	"sync"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// versionResolver is the subset of the semver plugin client that resolveVersion
// depends on. It is an interface so tests can substitute a fake without an
// installed plugin.
type versionResolver interface {
	RepoVersion(workDir string, opts semverplugin.Options) (*version.VersionResult, error)
}

// newSemverClient constructs the resolver used to compute versions. It is a
// package variable so tests can substitute a stub.
var newSemverClient = func() versionResolver { return semverplugin.NewClient() }

// resolveVersion resolves the repository version by running the semver plugin's
// `repo-version --json`. Golem does not compute versions in-core. It is
// injected into the build/deploy/publish/validate/test commands via their
// Deps.ResolveVersion field.
//
// The effective prerelease name is the --prerelease-name flag when set,
// otherwise the GOLEM_DEPLOY_PRERELEASE env var that a parent `deploy` command
// exports for its child invocations.
//
// Results are memoised for the life of the process, keyed by workDir and the
// effective prerelease name: a single command resolves the same version many
// times (`gol build` once for the repo and again for every project it
// builds in-process), and nothing a command does changes the answer. Errors
// are not cached, so a failed resolution is retried by the next caller.
func resolveVersion(workDir string) (*version.VersionResult, error) {
	prerelease := prereleaseName
	if prerelease == "" {
		prerelease = os.Getenv("GOLEM_DEPLOY_PRERELEASE")
	}

	key := versionCacheKey{workDir: workDir, prerelease: prerelease}
	if cached, ok := versionCache.Load(key); ok {
		return copyVersionResult(cached.(*version.VersionResult)), nil
	}

	result, err := newSemverClient().RepoVersion(workDir, semverplugin.Options{
		PrereleaseName: prerelease,
	})
	if err != nil || result == nil {
		return result, err
	}
	versionCache.Store(key, copyVersionResult(result))
	return result, nil
}

// versionCacheKey identifies one memoised version resolution.
type versionCacheKey struct {
	workDir    string
	prerelease string
}

// versionCache holds resolveVersion results for the life of the process.
var versionCache sync.Map

// copyVersionResult returns a copy so no caller can mutate a cached result.
func copyVersionResult(r *version.VersionResult) *version.VersionResult {
	c := *r
	return &c
}
