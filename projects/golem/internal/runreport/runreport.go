// Package runreport formats the half of a run's outcome that is otherwise
// invisible: the items a fail-fast loop never reached.
//
// A sequential golem run stops on the first failure and returns. The exit code
// is right and the failure is reported, but the items behind the failing one are
// discarded without a word — so "the run stopped early" is indistinguishable
// from "everything else passed" when the failure happens to be last, and
// indistinguishable from "there was nothing else" when it is first. The caller
// already holds the full list at the point it returns; this package only says
// what it knows.
package runreport

import (
	"fmt"
	"strings"
)

// maxNamed caps how many un-attempted names are listed before the remainder is
// summarised, so a repository with many projects or images still produces one
// readable line.
const maxNamed = 10

// Unattempted renders a one-line account of the items a sequential run did not
// reach, given the full ordered list and the index of the item that failed.
//
// It returns "" when there is nothing to add — the failure was the last item,
// or the index is outside the list. An empty return is the signal not to print,
// which is what keeps a complete run's output byte-for-byte unchanged.
//
// kind is the plural noun for the items ("projects", "images").
func Unattempted(kind string, all []string, failedIdx int) string {
	if failedIdx < 0 || failedIdx >= len(all) {
		return ""
	}
	return Skipped(kind, all[failedIdx], all[failedIdx+1:], len(all))
}

// Skipped renders the same account for a fail-fast run whose un-attempted
// items are not a contiguous tail of the list — a bounded-parallel session,
// where the items skipped after the first failure are whichever ones had not
// yet started. failedName is the item whose failure stopped the run, skipped
// the items never attempted because of it, and total the size of the run.
//
// As with Unattempted, an empty return is the signal not to print.
func Skipped(kind, failedName string, skipped []string, total int) string {
	if len(skipped) == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d %s not attempted after %s failed: %s",
		len(skipped), total, kind, failedName, nameList(skipped))
}

// nameList joins names for display, summarising the tail beyond maxNamed.
func nameList(names []string) string {
	if len(names) <= maxNamed {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamed], ", "), len(names)-maxNamed)
}
