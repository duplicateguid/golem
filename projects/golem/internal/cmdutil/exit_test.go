package cmdutil

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
)

func TestExitError(t *testing.T) {
	err := error(&ExitError{Code: ExitIntegrity, Err: fmt.Errorf("asset: %w", fs.ErrNotExist)})

	if got, want := err.Error(), "asset: file does not exist"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Error("errors.Is does not reach the wrapped error")
	}
}

func TestWorstExit(t *testing.T) {
	tests := []struct {
		a, b, want int
	}{
		{0, 0, 0},
		{0, ExitPartial, ExitPartial},
		{ExitPartial, ExitConsentRequired, ExitConsentRequired},
		{ExitConsentRequired, ExitFailure, ExitFailure},
		{ExitFailure, ExitIntegrity, ExitIntegrity},
		{ExitIntegrity, ExitFailure, ExitIntegrity},
		{ExitConsentRequired, 0, ExitConsentRequired},
		{2, ExitConsentRequired, 2},
		{ExitIntegrity, 2, ExitIntegrity},
	}
	for _, tt := range tests {
		if got := WorstExit(tt.a, tt.b); got != tt.want {
			t.Errorf("WorstExit(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
