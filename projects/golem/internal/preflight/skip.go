package preflight

import (
	"fmt"
	"io"

	"github.com/spf13/pflag"
)

// SkipEnvVar is the environment variable that bypasses the entire preflight.
const SkipEnvVar = "GOLEM_SKIP_PREFLIGHT"

// skipFlagName is the persistent flag that bypasses the entire preflight.
const skipFlagName = "skip-preflight"

// skipFlag holds the value bound to the --skip-preflight persistent flag.
// It is bound by [AddSkipFlag] and read by [SkipRequested].
var skipFlag bool

// AddSkipFlag registers the --skip-preflight persistent flag on flags,
// binding it to the package state that [SkipRequested] reads. The command
// wiring task calls this on the root command's persistent flags.
func AddSkipFlag(flags *pflag.FlagSet) {
	flags.BoolVar(&skipFlag, skipFlagName, false,
		"Bypass the entire preflight, including the required-tool checks. Debugging-only and unsupported.")
}

// SkipRequested reports whether the preflight should be bypassed entirely,
// via the --skip-preflight flag or GOLEM_SKIP_PREFLIGHT set to a truthy
// value. A bypass disables the whole preflight, including the tool checks, and is
// intended only for debugging; it is unsupported for normal use.
func SkipRequested() bool {
	return skipFlag || isTruthy(getenvFn(SkipEnvVar))
}

// WarnSkip prints an unmissable warning that the preflight is disabled. It is
// emitted on every run a bypass is active so the state is never silent.
func WarnSkip(w io.Writer) {
	_, _ = fmt.Fprintln(w,
		"⚠️  preflight DISABLED (--skip-preflight / "+SkipEnvVar+"): "+
			"tool and plugin checks are skipped. This is debugging-only and unsupported.")
}
