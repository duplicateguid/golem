package updater

import (
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// firstAttestationSafeGh is the oldest gh release whose `gh attestation verify`
// does not panic.
const firstAttestationSafeGh = "2.66.0"

// TestGhFloorIsNotLowered pins the only gh floor there is. gh is not a
// preflight requirement, so nothing but [requireGhVersion] stands between a
// too-old gh and a `gol update` that crashes verifying its download.
func TestGhFloorIsNotLowered(t *testing.T) {
	cmp, err := toolreq.Compare(attestationMinGhVersion, firstAttestationSafeGh)
	if err != nil {
		t.Fatalf("attestationMinGhVersion %q: %v", attestationMinGhVersion, err)
	}
	if cmp < 0 {
		t.Errorf("attestationMinGhVersion = %s, below %s", attestationMinGhVersion, firstAttestationSafeGh)
	}
}
