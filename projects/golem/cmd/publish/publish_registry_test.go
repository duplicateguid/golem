package publish

import (
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// TestNewPublishCmd_Run_GetwdFailure covers the top-of-Run guard where the
// pipeline cannot determine the working directory. os.Getwd is called directly
// (not through a seam), so the only test-only way to make it fail is to run from
// a directory that has been removed underneath us.
func TestNewPublishCmd_Run_GetwdFailure(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	resolveCalled := false
	d := Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			resolveCalled = true
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		Verbose: func() bool { return false },
	}
	cmd := NewPublishCmd(d)
	publishRegistry = "reg.example.com"

	exitCode := -1
	osExitFn = func(c int) { exitCode = c }

	chdirToRemovedDir(t)
	cmd.Run(cmd, nil)

	if exitCode != 1 {
		t.Errorf("exit code = %d, want 1 on getwd failure", exitCode)
	}
	if resolveCalled {
		t.Error("ResolveVersion must not run after the getwd guard fails")
	}
}
