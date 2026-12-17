package harness

import (
	"os"
	"testing"
)

func TestDisableToolTelemetry(t *testing.T) {
	t.Setenv(EnvGHTelemetry, "1")
	DisableToolTelemetry()
	if got := os.Getenv(EnvGHTelemetry); got != "0" {
		t.Errorf("%s = %q, want 0", EnvGHTelemetry, got)
	}
}
