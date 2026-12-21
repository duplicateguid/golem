package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRunWithoutGH(t *testing.T) {
	before := os.Getenv("PATH")
	var standIn string
	got := RunWithoutGH(func() int {
		var err error
		if standIn, err = exec.LookPath("gh"); err != nil {
			t.Fatalf("no gh on PATH: %v", err)
		}
		if err := exec.Command("gh", "api", "user").Run(); err == nil {
			t.Error("the stand-in gh succeeded")
		}
		return 7
	})

	if got != 7 {
		t.Errorf("exit code = %d, want run's", got)
	}
	if after := os.Getenv("PATH"); after != before {
		t.Errorf("PATH = %q, want it restored", after)
	}
	if _, err := os.Stat(filepath.Dir(standIn)); !os.IsNotExist(err) {
		t.Errorf("stand-in directory kept: %v", err)
	}
}

func TestRunWithoutGH_NoTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("TMPDIR does not name the temp directory on Windows")
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))

	got := RunWithoutGH(func() int {
		t.Error("ran without the stand-in")
		return 0
	})

	if got != 1 {
		t.Errorf("exit code = %d, want 1", got)
	}
}
