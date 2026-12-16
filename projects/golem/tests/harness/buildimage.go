package harness

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// EnvAllowNoImage names the opt-in that permits an e2e run with no build image
// present. It is read only as an explicit escape hatch for local development;
// the default is fail-closed, because defaulting to permissive is the bug this
// is about — a suite that skips every test still prints "ok" and exits 0, so an
// inert run is indistinguishable from a passing one.
const EnvAllowNoImage = "GOLEM_E2E_ALLOW_NO_IMAGE"

// BuildImage records one build image the e2e suite can exercise and whether it
// is present locally. MissingReason is empty when the image is present, and
// otherwise explains the absence (image not pulled, docker CLI missing, ...) so
// the gate's diagnosis can quote it per image rather than emitting one opaque
// "nothing to run".
type BuildImage struct {
	// Label is the human name of the language suite the image backs, e.g.
	// "python" or "pnpm".
	Label string
	// Ref is the (qualified) image reference that was inspected, shown so an
	// operator can see exactly which tag was looked for.
	Ref string
	// MissingReason is empty when the image is present locally; otherwise it is
	// the reason it is unavailable.
	MissingReason string
}

// Present reports whether the image is available locally.
func (b BuildImage) Present() bool { return b.MissingReason == "" }

// BuildImageGate reports why the e2e suite must not proceed, or nil when it may.
//
// The suite may proceed as soon as *one* build image is present: the per-test
// requireImage skip then runs that language's suite and cleanly skips the
// other, which is the mixed-runner case CI relies on to split the languages
// into single-image jobs. It is only the zero-image case that is a defect —
// every test skips, the package prints "ok" and exits 0, and a run that
// asserted nothing looks exactly like a run that passed everything. That
// case fails closed unless allowNoImage explicitly opts into an empty run.
func BuildImageGate(images []BuildImage, allowNoImage bool) error {
	for _, img := range images {
		if img.Present() {
			return nil
		}
	}
	if allowNoImage {
		return nil
	}

	var b strings.Builder
	b.WriteString("no e2e build image is present locally, so every test would skip and the suite " +
		"would still exit 0 — refusing to report success for a tier that executed nothing")
	for _, img := range images {
		reason := img.MissingReason
		if reason == "" {
			// Defensive: a present image would have returned nil above, so this
			// branch means the caller passed an inconsistent record.
			reason = "present"
		}
		_, _ = fmt.Fprintf(&b, "\n  - %s image %q: %s", img.Label, img.Ref, reason)
	}
	_, _ = fmt.Fprintf(&b, "\npull or build at least one image, or set %s=1 to allow an intentionally empty run", EnvAllowNoImage)
	return errors.New(b.String())
}

// MustHaveBuildImage terminates the process with a non-zero status and an
// actionable diagnosis when BuildImageGate rejects the run. Like
// MustResolveGolemBin it deliberately does NOT skip: a skip still exits 0,
// which is the very signal experience shows cannot be trusted to mean "the tier ran".
func MustHaveBuildImage(suite string, images []BuildImage, allowNoImage bool) {
	if err := BuildImageGate(images, allowNoImage); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "%s suite refusing to run: %v\n", suite, err)
		os.Exit(1)
	}
}

// AllowNoImage reports whether the no-image opt-in is set to a truthy value. It
// is intentionally strict about what counts as opting in: an accidental empty
// or "0"/"false" value must not silently re-open the permissive default.
func AllowNoImage() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvAllowNoImage))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
