// Package preflight owns the Golem preflight *policy*: the checks that
// run on (almost) every Golem invocation to guarantee the environment is
// ready before a build, deploy or publish begins.
//
// The preflight only CHECKS: it verifies required tools
// against the supported version ranges in [toolreq], reports, and gives a
// copy-pasteable hint. It never installs tools, bootstraps aqua or edits shell
// profiles. Besides the checks it provides three reusable primitives:
//
//   - CI / TTY detection ([IsCI], [IsInteractive]) — the single canonical
//     definition of "are we in CI?" for all of Golem.
//   - A success cache (a timestamped `preflight-ok` stamp in the config dir)
//     so a satisfied preflight is a near-zero, stat-only no-op on every run.
//   - A skip/bypass mechanism ([SkipRequested]) via the GOLEM_SKIP_PREFLIGHT
//     environment variable and the --skip-preflight persistent flag.
//
// The package has no dependency on internal/generators: preflight policy must
// not live in the wizard package.
package preflight

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// CheckFunc performs the actual preflight verification (required-tool ranges,
// plugin checks, …). It returns nil when the environment
// satisfies the preflight and a non-nil error otherwise. Later F1 tasks
// supply the concrete implementation; the foundation treats a nil CheckFunc
// as an unconditional success (report-only).
type CheckFunc func() error

// ErrTolerated marks a check outcome the command may continue past even though
// something the check covers was NOT verified as satisfied: a local
// warn-and-continue (a tool at the wrong version, a missing tool, a semver
// plugin major skew), or a probe that never completed.
//
// [Run] returns nil for it, so the command proceeds exactly as before, but it
// writes no success stamp. A stamp is a claim that its scope was verified, and
// a tolerated finding is precisely the case where it was not. Stamping it made
// the warning fire once and then fall silent for the stamp's whole TTL;
// without a stamp the next invocation re-checks and warns again, until the
// environment is fixed.
//
// A check returns it wrapped, for context, and never joined with a hard
// failure: [RunAll] is the composition that keeps the two apart.
var ErrTolerated = errors.New("preflight: continuing without every requirement verified as satisfied")

// RunAll composes checks into one [CheckFunc] that runs them in order.
//
// A hard failure stops the sequence and is returned as-is, so one failure never
// cascades into confusing downstream errors. A tolerated outcome
// ([ErrTolerated]) does not stop it — the checks after it still run and still
// warn — but it is remembered, and the tolerated outcomes are returned joined
// once every check has run, so [Run] continues the command without stamping.
// Because a hard failure returns before anything is joined, the result can
// never be a hard failure disguised as a tolerated one.
func RunAll(checks ...CheckFunc) CheckFunc {
	return func() error {
		var tolerated []error
		for _, check := range checks {
			err := check()
			if err == nil {
				continue
			}
			if !errors.Is(err, ErrTolerated) {
				return err
			}
			tolerated = append(tolerated, err)
		}
		return errors.Join(tolerated...)
	}
}

// Options configures a single [Run] of the preflight.
type Options struct {
	// ConfigDir is the directory holding the success stamp. It is typically
	// the result of config.ConfigDir().
	ConfigDir string

	// TTL is how long a success stamp is honored before the preflight
	// re-runs. Values <= 0 fall back to [DefaultTTL] (24h). The concrete
	// value is sourced from config by the config task.
	TTL time.Duration

	// Check is the verification to run on a cache miss. When nil the run is
	// treated as a successful no-op, which is the report-only behavior of the
	// F1 foundation before the tool checks were wired in.
	Check CheckFunc

	// Scope states what Check actually verifies: the operation set, the
	// strict/permissive policy and the CLI build. It is BOTH the key the
	// success cache is consulted with and the description recorded when Check
	// passes, so a stamp can only ever satisfy a command whose requirements
	// the stamped run genuinely covered.
	//
	// The zero value is the honest description of a run that verifies no
	// tools, so a caller that forgets to set it under-claims (its stamp
	// satisfies almost nothing) instead of over-claiming.
	Scope Scope

	// ReadOnly marks a command that only reports. Its pass is stamped into a
	// config directory that exists, but never creates one.
	ReadOnly bool

	// Stderr receives the bypass warning and non-fatal stamp-write warnings.
	// Defaults to os.Stderr when nil.
	Stderr io.Writer
}

// mayStamp reports whether a success may be recorded. A command that only
// reports, or that uses no tools, is not a reason to create the config
// directory.
func (o Options) mayStamp() bool {
	if !o.ReadOnly && len(o.Scope.Operations) > 0 {
		return true
	}
	_, err := statFn(o.ConfigDir)
	return err == nil
}

// Run executes the preflight policy:
//
//  1. If a bypass is requested ([SkipRequested]) it emits an unmissable
//     warning and returns nil without checking anything.
//  2. If a fresh success stamp COVERING opts.Scope exists it returns nil
//     immediately. This cache-hit path is a single file read: it performs no
//     exec.LookPath, no subprocess and no network call, keeping the every-run
//     cost near zero. A stamp that recorded a narrower scope, a more
//     permissive policy, a different CLI build or different required-tool
//     ranges is not a hit — see cache.go.
//  3. Otherwise it runs Check. On failure it returns the error and writes no
//     stamp, so the next invocation re-checks. On a tolerated outcome
//     ([ErrTolerated]) it returns nil, so the command continues, but it also
//     writes no stamp: something in scope was not verified as satisfied, so
//     the next invocation re-checks and warns again. Only on full
//     success does it write a stamp recording exactly opts.Scope, and only
//     then creating opts.ConfigDir if the command does more than report.
func Run(opts Options) error {
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	if SkipRequested() {
		WarnSkip(stderr)
		return nil
	}

	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}

	if IsFresh(opts.ConfigDir, ttl, opts.Scope) {
		return nil
	}

	if opts.Check != nil {
		if err := opts.Check(); err != nil {
			if errors.Is(err, ErrTolerated) {
				return nil
			}
			return err
		}
	}

	stampSuccess(opts, stderr)
	return nil
}

// stampSuccess records a full success. A failure to record it only costs the
// next invocation a re-check, so it is reported and not returned.
func stampSuccess(opts Options, stderr io.Writer) {
	if !opts.mayStamp() {
		return
	}
	if err := WriteStamp(opts.ConfigDir, opts.Scope); err != nil {
		_, _ = fmt.Fprintf(stderr, "warning: could not write preflight stamp: %v\n", err)
	}
}
