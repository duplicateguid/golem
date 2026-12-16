package preflight

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestMintakaSkewCheck(t *testing.T) {
	resolveErr := errors.New("mintaka not found on PATH")

	tests := []struct {
		name          string
		ci            bool
		version       string
		versionErr    error
		compatMajor   int
		wantErr       bool
		wantSentinel  bool
		wantTolerated bool // continue, but write no stamp
		wantContains  []string
		wantAbsent    []string
		wantSilent    bool
	}{
		{
			name:        "compatible is silent",
			version:     "1.4.2",
			compatMajor: 1,
			wantSilent:  true,
		},
		{
			name:          "skew local warns and continues",
			ci:            false,
			version:       "2.0.0",
			compatMajor:   1,
			wantTolerated: true,
			wantContains:  []string{"mintaka", "major 2", "requires mintaka major 1", "continuing"},
		},
		{
			name:          "skew local names the major and never recommends a tools install",
			version:       "2.0.0",
			compatMajor:   1,
			wantTolerated: true,
			wantContains:  []string{"requires mintaka major 1", "mintaka 1.x first on your PATH"},
			wantAbsent:    []string{"gol tools install", "gol plugin install", "--required"},
		},
		{
			name:         "skew in CI names the major and never recommends a tools install",
			ci:           true,
			version:      "2.0.0",
			compatMajor:  1,
			wantErr:      true,
			wantSentinel: true,
			wantContains: []string{"requires mintaka major 1", "mintaka 1.x first on your PATH"},
			wantAbsent:   []string{"gol tools install", "gol plugin install", "--required"},
		},
		{
			name:          "an older major than required is a skew too",
			version:       "1.9.0",
			compatMajor:   2,
			wantTolerated: true,
			wantContains:  []string{"major 1", "requires mintaka major 2"},
		},
		{
			name:         "skew CI hard-fails",
			ci:           true,
			version:      "2.0.0",
			compatMajor:  1,
			wantErr:      true,
			wantSentinel: true,
			wantContains: []string{"major 2", "requires mintaka major 1"},
		},
		{
			name:          "unresolved version warns in CI (not a skew)",
			ci:            true,
			versionErr:    resolveErr,
			compatMajor:   1,
			wantTolerated: true,
			wantContains:  []string{"could not determine mintaka version", "skipping"},
		},
		{
			name:          "unparseable version warns and continues",
			ci:            true,
			version:       "dev",
			compatMajor:   1,
			wantTolerated: true,
			wantContains:  []string{"could not parse mintaka version", "skipping"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapVar(t, &mintakaVersionFn, func() (string, error) { return tt.version, tt.versionErr })
			swapVar(t, &mintakaCompatibleMajorFn, func() int { return tt.compatMajor })

			var stderr bytes.Buffer
			err := MintakaSkewCheck{CI: tt.ci, Stderr: &stderr}.Check()

			assertCheckOutcome(t, err, tt.wantErr, tt.wantTolerated)
			if tt.wantSentinel && !errors.Is(err, ErrMintakaVersionSkew) {
				t.Fatalf("Check() error = %v, want it to wrap ErrMintakaVersionSkew", err)
			}
			if tt.wantSilent && stderr.Len() != 0 {
				t.Errorf("expected silent success, got stderr = %q", stderr.String())
			}
			// A CI skew is reported via the returned error; other cases via
			// stderr. Assert substrings against whichever carries the message.
			combined := stderr.String()
			if err != nil {
				combined += err.Error()
			}
			assertMintakaOutput(t, combined, tt.wantContains, tt.wantAbsent)
		})
	}
}

// assertMintakaOutput asserts output carries every wanted substring and none
// of the absent ones.
func assertMintakaOutput(t *testing.T, output string, want, absent []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(output, w) {
			t.Errorf("output = %q, want it to contain %q", output, w)
		}
	}
	for _, a := range absent {
		if strings.Contains(output, a) {
			t.Errorf("output = %q, want it not to contain %q", output, a)
		}
	}
}

// TestMintakaSkewCheck_AsCheckFunc verifies the adapter runs the same policy.
func TestMintakaSkewCheck_AsCheckFunc(t *testing.T) {
	swapVar(t, &mintakaVersionFn, func() (string, error) { return "9.9.9", nil })
	swapVar(t, &mintakaCompatibleMajorFn, func() int { return 1 })

	err := MintakaSkewCheck{CI: true, Stderr: &bytes.Buffer{}}.AsCheckFunc()()
	if !errors.Is(err, ErrMintakaVersionSkew) {
		t.Fatalf("AsCheckFunc() error = %v, want ErrMintakaVersionSkew", err)
	}
}
