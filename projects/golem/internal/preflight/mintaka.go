package preflight

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/mintaka"
)

// mintaka.go owns the mintaka version-skew check: a preflight
// [CheckFunc] that verifies the installed mintaka's MAJOR matches the version
// Golem's `@v1` repo-version JSON contract requires ([mintaka.CompatibleMajor]).
//
// It is composed into the preflight AFTER the mandatory [ToolCheck] so mintaka
// is guaranteed resolvable on PATH before its version is queried. Policy mirrors
// the mandatory-tier CI/local split: a definite major skew is a hard error in CI
// and a warn-and-continue locally. A version that cannot be resolved or parsed
// is a warning in both modes — the check never guesses a skew it cannot prove.
// Neither warning is a verification, so both are tolerated ([ErrTolerated]):
// the run continues but writes no success stamp.
//
// ── How this composes with the minimum check ─────────────────
// The [ToolCheck] verifies mintaka against its MINIMUM version in toolreq and
// has no upper bound, so it never flags a newer mintaka. This check is what
// asks the contract question "does the installed binary speak the JSON wire
// contract this CLI was compiled against?" from the compiled-in
// [mintaka.CompatibleMajor]. It is the only guard against a mintaka major the
// CLI cannot parse. Its remediation therefore names the major this Golem
// needs and never recommends `gol tools install mintaka`: that installs the
// manifest pin, which never downgrades a copy the user already has.

// mintakaVersionFn resolves the installed mintaka version string. It is a seam
// so unit tests exercise the skew policy without a real mintaka subprocess. It
// reuses the mintaka client's single exec seam under the hood.
var mintakaVersionFn = func() (string, error) { return mintaka.NewClient().Version() }

// mintakaCompatibleMajorFn reports the mintaka MAJOR this CLI is built against.
// It is a seam so tests can drive the skew/compatible branches deterministically
// without editing the compiled-in constant.
var mintakaCompatibleMajorFn = func() int { return mintaka.CompatibleMajor }

// ErrMintakaVersionSkew is returned (wrapped) when the installed mintaka major
// is incompatible in CI. Callers may test for it with [errors.Is].
var ErrMintakaVersionSkew = errors.New("mintaka version skew")

// MintakaSkewCheck verifies the installed mintaka MAJOR is compatible with this
// Golem CLI. Plug it into [Run] as a [CheckFunc] via [MintakaSkewCheck.Check]
// or [MintakaSkewCheck.AsCheckFunc]; because [Run] invokes the check only on a
// cache miss, the mintaka subprocess never runs on the hot (cache-hit) path.
type MintakaSkewCheck struct {
	// CI selects the failure policy: a detected major skew is a hard error in
	// CI and a warning locally. Callers set this from [IsCI].
	CI bool

	// Stderr receives the warning (local skew) or the diagnostic notes when the
	// version cannot be resolved. Defaults to os.Stderr when nil.
	Stderr io.Writer
}

// AsCheckFunc adapts the check to the [CheckFunc] seam consumed by [Run].
func (c MintakaSkewCheck) AsCheckFunc() CheckFunc {
	return c.Check
}

// errMintakaTolerated is the outcome of a skew check that let the run continue
// without mintaka's major verified as compatible. See [ErrTolerated].
var errMintakaTolerated = fmt.Errorf("%w: mintaka major not verified as compatible", ErrTolerated)

// Check runs the mintaka version-skew verification and applies the CI/local
// policy. It resolves the installed mintaka version, parses its major, and
// returns nil when the major is compatible. An unresolvable or unparseable
// version warns and continues (skew cannot be proven); a definite mismatch is
// a hard error in CI and a warning locally. Every outcome that continues
// without a verified-compatible major is tolerated ([ErrTolerated]), so it
// writes no success stamp and is re-checked on the next run.
func (c MintakaSkewCheck) Check() error {
	ver, err := mintakaVersionFn()
	if err != nil {
		c.warnf("preflight: could not determine mintaka version (%v); skipping version-skew check", err)
		return errMintakaTolerated
	}
	major, err := mintaka.MajorOf(ver)
	if err != nil {
		c.warnf("preflight: could not parse mintaka version %q (%v); skipping version-skew check", ver, err)
		return errMintakaTolerated
	}
	if major == mintakaCompatibleMajorFn() {
		return nil
	}
	return c.reportSkew(ver, major)
}

// reportSkew emits the incompatible-major outcome: a hard error in CI, a
// tolerated warn-and-continue locally.
func (c MintakaSkewCheck) reportSkew(ver string, major int) error {
	want := mintakaCompatibleMajorFn()
	msg := fmt.Sprintf(
		"installed mintaka is major %d (%s) but this Golem CLI requires mintaka major %d "+
			"(the @v%d repo-version JSON contract) — put a mintaka %d.x first on your PATH "+
			"(or use a Golem release that supports mintaka %d) and re-run",
		major, ver, want, want, want, major)
	if c.CI {
		return fmt.Errorf("%w: %s", ErrMintakaVersionSkew, msg)
	}
	c.warnf("⚠️  preflight: %s; continuing", msg)
	return errMintakaTolerated
}

// warnf writes a single line to the check's stderr.
func (c MintakaSkewCheck) warnf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.stderr(), format+"\n", args...)
}

// stderr resolves the writer for warnings, defaulting to os.Stderr.
func (c MintakaSkewCheck) stderr() io.Writer {
	if c.Stderr == nil {
		return os.Stderr
	}
	return c.Stderr
}
