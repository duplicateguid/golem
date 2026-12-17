package harness

import "os"

// EnvGHTelemetry is the GitHub CLI's telemetry switch. "0" turns it off.
const EnvGHTelemetry = "GH_TELEMETRY"

// DisableToolTelemetry turns off the GitHub CLI's telemetry for this process
// and every child it starts. A suite's TestMain calls it before m.Run.
//
// The suites run gol with HOME set to a t.TempDir(), and gol runs `gh api` for
// its release check. With telemetry on, gh writes ~/.local/state/gh/device-id
// under that HOME, and under a loaded suite that write can land after the
// test's TempDir cleanup, leaving a /tmp/Test* directory holding nothing but
// that file behind. With telemetry off gh writes nothing there.
// os.Setenv fails only for an invalid name or value, and both are constant.
func DisableToolTelemetry() {
	_ = os.Setenv(EnvGHTelemetry, "0")
}
