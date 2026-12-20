package preflight

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

// semver.go owns the semver plugin check: a preflight [CheckFunc] that requires
// the plugin golem takes versions from, at a version in the semver
// requirement's Range (§9.4), which Golem's `@v1` repo-version JSON contract
// sets ([semverplugin.CompatibleMajor]).
//
// The version is read from the installed plugin's manifest, so the check runs
// no subprocess. A missing plugin fails the command that resolves a version,
// locally and in CI. A version outside the range is a hard error in CI and a
// warn-and-continue locally. A version that cannot be parsed is a warning in
// both modes — the check never guesses a skew it cannot prove. Every warning
// is tolerated ([ErrTolerated]): the run continues but writes no success stamp.

// semverVersionFn reads the installed plugin's version. It is a seam so unit
// tests exercise the policy without an installed plugin.
var semverVersionFn = semverplugin.InstalledVersion

// semverRangeFn reports the range of plugin versions this CLI accepts: the
// semver requirement's Range (§6.1, §9.4), which is built from
// [semverplugin.CompatibleMajor]. It is a seam so tests can drive the skew
// and compatible branches.
var semverRangeFn = func() string {
	if req, ok := plugin.FindRequirement(semverPluginName); ok && req.Range != "" {
		return req.Range
	}
	return "^" + strconv.Itoa(semverplugin.CompatibleMajor) + ".0.0"
}

// semverPluginName is the name the semver plugin is installed under.
const semverPluginName = "semver"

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
	if _, err := semverplugin.MajorOf(ver); err != nil {
		c.warnf("preflight: %v; skipping version-skew check", err)
		return errSemverTolerated
	}
	accepted, err := vrange.Parse(semverRangeFn())
	if err != nil {
		c.warnf("preflight: the semver requirement: %v; skipping version-skew check", err)
		return errSemverTolerated
	}
	in, err := accepted.Contains(ver)
	if err != nil {
		c.warnf("preflight: semver plugin version: %v; skipping version-skew check", err)
		return errSemverTolerated
	}
	if in {
		return nil
	}
	return c.reportSkew(ver, accepted)
}

// reportSkew emits the out-of-range outcome: a hard error in CI, a tolerated
// warn-and-continue locally.
func (c SemverCheck) reportSkew(ver string, accepted vrange.Range) error {
	msg := fmt.Sprintf(
		"the installed semver plugin is %s, outside %s, the versions this Golem CLI accepts: "+
			"it requires a semver plugin in %s (the @v%d repo-version JSON contract) — install one "+
			"(`gol plugin install 'semver@%s' --force`, or use a Golem release that supports %s) and re-run",
		ver, accepted, accepted, semverplugin.CompatibleMajor, accepted, ver)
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
