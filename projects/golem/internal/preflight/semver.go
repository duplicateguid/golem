package preflight

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

// semver.go owns the semver plugin check: a preflight [CheckFunc] that requires
// the plugin golem takes versions from, at the MAJOR Golem's `@v1`
// repo-version JSON contract needs ([semverplugin.CompatibleMajor]).
//
// The version is read from the installed plugin's manifest, so the check runs
// no subprocess. A missing plugin fails the command that resolves a version,
// locally and in CI. A definite major skew is a hard error in CI and a
// warn-and-continue locally. A version that cannot be parsed is a warning in
// both modes — the check never guesses a skew it cannot prove. Every warning
// is tolerated ([ErrTolerated]): the run continues but writes no success stamp.

// semverVersionFn reads the installed plugin's version. It is a seam so unit
// tests exercise the policy without an installed plugin.
var semverVersionFn = semverplugin.InstalledVersion

// semverCompatibleMajorFn reports the plugin MAJOR this CLI is built against.
// It is a seam so tests can drive the skew and compatible branches.
var semverCompatibleMajorFn = func() int { return semverplugin.CompatibleMajor }

// ErrSemverVersionSkew is returned (wrapped) when the installed plugin's major
// is incompatible in CI. Callers may test for it with [errors.Is].
var ErrSemverVersionSkew = errors.New("semver plugin version skew")

// SemverCheck verifies the semver plugin is installed at a compatible major.
type SemverCheck struct {
	// CI selects the failure policy for a major skew.
	CI bool

	// Required says the command about to run resolves a version, so a missing
	// plugin stops it. Otherwise a missing plugin only warns.
	Required bool

	// PluginDir is the directory installed plugins are in.
	PluginDir string

	// Stderr receives the warnings. Defaults to os.Stderr when nil.
	Stderr io.Writer
}

// AsCheckFunc adapts the check to the [CheckFunc] seam consumed by [Run].
func (c SemverCheck) AsCheckFunc() CheckFunc {
	return c.Check
}

// errSemverTolerated is the outcome of a check that let the run continue
// without the plugin verified. See [ErrTolerated].
var errSemverTolerated = fmt.Errorf("%w: semver plugin not verified", ErrTolerated)

// Check applies the policy to the installed plugin.
func (c SemverCheck) Check() error {
	ver, err := semverVersionFn(c.PluginDir)
	if err != nil {
		if c.Required {
			return err
		}
		c.warnf("⚠️  preflight: %v", err)
		return errSemverTolerated
	}
	major, err := semverplugin.MajorOf(ver)
	if err != nil {
		c.warnf("preflight: %v; skipping version-skew check", err)
		return errSemverTolerated
	}
	if major == semverCompatibleMajorFn() {
		return nil
	}
	return c.reportSkew(ver, major)
}

// reportSkew emits the incompatible-major outcome: a hard error in CI, a
// tolerated warn-and-continue locally.
func (c SemverCheck) reportSkew(ver string, major int) error {
	want := semverCompatibleMajorFn()
	msg := fmt.Sprintf(
		"the installed semver plugin is major %d (%s) but this Golem CLI requires major %d "+
			"(the @v%d repo-version JSON contract) — install a %d.x semver plugin "+
			"(or use a Golem release that supports major %d) and re-run",
		major, ver, want, want, want, major)
	if c.CI {
		return fmt.Errorf("%w: %s", ErrSemverVersionSkew, msg)
	}
	c.warnf("⚠️  preflight: %s; continuing", msg)
	return errSemverTolerated
}

// warnf writes a single line to the check's stderr.
func (c SemverCheck) warnf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.stderr(), format+"\n", args...)
}

// stderr resolves the writer for warnings, defaulting to os.Stderr.
func (c SemverCheck) stderr() io.Writer {
	if c.Stderr == nil {
		return os.Stderr
	}
	return c.Stderr
}
