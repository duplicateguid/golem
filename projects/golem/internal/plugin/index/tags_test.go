package index

import (
	"context"
	"errors"
	"testing"
)

func TestIsNotFound(t *testing.T) {
	tests := []struct {
		output string
		want   bool
	}{
		{output: "gh: Not Found (HTTP 404)", want: true},
		{output: "release not found", want: true},
		{output: "gh: repos/a/b/releases/tags/v1.404.0: HTTP 502"},
		{output: ""},
	}
	for _, tt := range tests {
		if got := IsNotFound(tt.output); got != tt.want {
			t.Errorf("IsNotFound(%q) = %v, want %v", tt.output, got, tt.want)
		}
	}
}

func TestIsReleaseVersion(t *testing.T) {
	for v, want := range map[string]bool{"1.2.3": true, "v1.2.3": true, "1.2": false, "dev": false} {
		if got := IsReleaseVersion(v); got != want {
			t.Errorf("IsReleaseVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

// TestResolverRefusesOversizedOutput holds a runner that ignores the output
// limit to it all the same.
func TestResolverRefusesOversizedOutput(t *testing.T) {
	huge := func(context.Context, ...string) ([]byte, error) {
		return make([]byte, maxListingBytes+1), nil
	}

	_, listErr := CandidateTags(context.Background(), huge, acmeA, "semver", "v{version}", nil)
	_, ok, readErr := ReleaseByTag(context.Background(), huge, acmeA, "v1.0.0")

	if !errors.Is(listErr, errTooLarge) || !errors.Is(readErr, errTooLarge) || ok {
		t.Errorf("CandidateTags = %v, ReleaseByTag = %v, %v; want %v", listErr, ok, readErr, errTooLarge)
	}
}
