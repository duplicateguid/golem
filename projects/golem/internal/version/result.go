package version

// VersionResult holds the computed version details passed to invocation images
// as env vars. It is populated by running the semver plugin's `repo-version`
// (see internal/semverplugin); Golem does not compute versions in-core.
type VersionResult struct {
	// VersionTag is the full computed version tag.
	// e.g. "1.2.3" or "1.2.3-beta.5.h3b51683d"
	// Exposed as VERSION_TAG.
	VersionTag string

	// BaseVersion is the base version in major.minor.patch format.
	// e.g. "1.2.3"
	// Exposed as BASE_VERSION.
	BaseVersion string

	// IsRelease indicates whether this is a release build.
	// True when version.yaml has no "name" field.
	// Exposed as IS_RELEASE.
	IsRelease bool
}
