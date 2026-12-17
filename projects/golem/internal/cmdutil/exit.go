package cmdutil

import "slices"

// Exit codes of the `gol plugin …` commands (plugin spec §0.2). Success is 0.
const (
	// ExitFailure is any failure the other codes do not name.
	ExitFailure = 1
	// ExitInvalidName: the plugin name given is not one. Refused before
	// anything is read or written; it ranks as a failure.
	ExitInvalidName = 2
	// ExitConsentRequired: a hook needs consent that could not be asked for.
	ExitConsentRequired = 3
	// ExitIntegrity: a checksum mismatch, a changed release asset or a lock
	// failure.
	ExitIntegrity = 4
	// ExitPartial: some repos refreshed and some failed.
	ExitPartial = 5
)

// exitPrecedence ranks the codes when one command handles several plugins:
// integrity outranks everything, success is last.
var exitPrecedence = []int{ExitIntegrity, ExitFailure, ExitConsentRequired, ExitPartial, 0}

// ExitError asks gol to exit with Code. It reads as the failure it wraps.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }

// Unwrap gives errors.Is and errors.As the wrapped failure.
func (e *ExitError) Unwrap() error { return e.Err }

// WorstExit returns whichever of the two codes a command handling both
// results exits with. A code outside §0.2 counts as ExitFailure.
func WorstExit(a, b int) int {
	if exitRank(b) < exitRank(a) {
		return b
	}
	return a
}

func exitRank(code int) int {
	if i := slices.Index(exitPrecedence, code); i >= 0 {
		return i
	}
	return slices.Index(exitPrecedence, ExitFailure)
}
