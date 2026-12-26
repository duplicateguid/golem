//go:build !windows

package validate

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"udit.ca/golem/internal/live"
	"udit.ca/golem/internal/scans"
)

// Windows has no call that sends this process an interrupt, so the test is for
// the others.

// TestScanAndRecord_InterruptOfAnOuterTreeIsNotScannedAgain covers a tree
// around the whole scan, where grype only ends with its own error.
func TestScanAndRecord_InterruptOfAnOuterTreeIsNotScannedAgain(t *testing.T) {
	t.Cleanup(live.Headless())
	grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
	grype.intercept = func([]string) (bool, error) {
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			return true, err
		}
		<-live.Context().Done()
		return true, exitError(1)
	}
	root, dir := scannedRepo(t, nil), t.TempDir()

	err := live.Run(live.Options{Visible: true}, func() error {
		return ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false))
	})

	if !errors.Is(err, live.ErrInterrupted) {
		t.Errorf("error = %v, want the interrupt", err)
	}
	if len(grype.args) != 1 || savedScans(t, dir) != nil {
		t.Errorf("grype ran %d times, saved %+v; want one run and nothing saved", len(grype.args), savedScans(t, dir))
	}
}
