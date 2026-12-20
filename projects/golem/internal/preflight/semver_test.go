package preflight

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

func TestSemverCheck(t *testing.T) {
	missing := semverplugin.ErrNotInstalled

	tests := []struct {
		name          string
		ci            bool
		required      bool
		version       string
		versionErr    error
		accepted      string
		wantErr       error
		wantTolerated bool // continue, but write no stamp
		wantContains  []string
		wantSilent    bool
	}{
		{name: "compatible is silent", required: true, version: "1.4.2", accepted: "^1.0.0", wantSilent: true},
		{name: "a narrower range holds it", required: true, version: "1.4.2", accepted: ">=1.4.0 <1.5.0", wantSilent: true},
		{
			name:          "skew local warns and continues",
			required:      true,
			version:       "2.0.0",
			accepted:      "^1.0.0",
			wantTolerated: true,
			wantContains:  []string{"is 2.0.0, outside ^1.0.0", "continuing"},
		},
		{
			name:         "skew CI hard-fails",
			ci:           true,
			required:     true,
			version:      "2.0.0",
			accepted:     "^1.0.0",
			wantErr:      ErrSemverVersionSkew,
			wantContains: []string{"is 2.0.0, outside ^1.0.0"},
		},
		{
			name:          "an older major than required is a skew too",
			version:       "1.9.0",
			accepted:      "^2.0.0",
			wantTolerated: true,
			wantContains:  []string{"is 1.9.0, outside ^2.0.0"},
		},
		{
			name:         "below a minimum minor is a skew",
			ci:           true,
			version:      "1.1.0",
			accepted:     "^1.2",
			wantErr:      ErrSemverVersionSkew,
			wantContains: []string{"outside ^1.2", "requires a semver plugin in ^1.2", "`gol plugin install 'semver@^1.2' --force`"},
		},
		{
			name:          "an unparsable requirement warns and continues",
			version:       "1.1.0",
			accepted:      "one",
			wantTolerated: true,
			wantContains:  []string{"the semver requirement", "skipping"},
		},
		{
			name:          "a version the range cannot read warns and continues",
			version:       "1.1",
			accepted:      "^1",
			wantTolerated: true,
			wantContains:  []string{"semver plugin version", "skipping"},
		},
		{name: "missing fails locally when required", required: true, versionErr: missing, wantErr: missing},
		{name: "missing fails in CI when required", ci: true, required: true, versionErr: missing, wantErr: missing},
		{
			name:          "missing only warns when not required",
			ci:            true,
			versionErr:    missing,
			wantTolerated: true,
			wantContains:  []string{"not installed"},
		},
		{
			name:          "unparseable version warns and continues",
			ci:            true,
			required:      true,
			version:       "dev",
			accepted:      "^1.0.0",
			wantTolerated: true,
			wantContains:  []string{"cannot parse major", "skipping"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapVar(t, &semverVersionFn, func(string) (string, error) { return tt.version, tt.versionErr })
			swapVar(t, &semverRangeFn, func() string { return tt.accepted })

			var stderr bytes.Buffer
			err := SemverCheck{CI: tt.ci, Required: tt.required, Stderr: &stderr}.Check()

			assertCheckOutcome(t, err, tt.wantErr != nil, tt.wantTolerated)
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("Check() error = %v, want it to wrap %v", err, tt.wantErr)
			}
			if tt.wantSilent && stderr.Len() != 0 {
				t.Errorf("expected silent success, got stderr = %q", stderr.String())
			}
			combined := stderr.String()
			if err != nil {
				combined += err.Error()
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(combined, want) {
					t.Errorf("output = %q, want it to contain %q", combined, want)
				}
			}
		})
	}
}

// TestSemverCheck_AsCheckFunc verifies the adapter runs the same policy.
func TestSemverCheck_AsCheckFunc(t *testing.T) {
	swapVar(t, &semverVersionFn, func(string) (string, error) { return "9.9.9", nil })

	err := SemverCheck{CI: true, Stderr: &bytes.Buffer{}}.AsCheckFunc()()
	if !errors.Is(err, ErrSemverVersionSkew) {
		t.Fatalf("AsCheckFunc() error = %v, want ErrSemverVersionSkew", err)
	}
}

// TestSemverRange_FromRequirement checks the default range is the semver
// requirement's.
func TestSemverRange_FromRequirement(t *testing.T) {
	if got := semverRangeFn(); got != "^1.0.0" {
		t.Errorf("semverRangeFn() = %q, want the requirement's ^1.0.0", got)
	}
}
