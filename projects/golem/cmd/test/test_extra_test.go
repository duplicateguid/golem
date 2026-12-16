package test

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// TestNewTestCmd_NoClusterError exercises the PersistentPreRunE cluster-
// resolution branch: with no --cluster flag and no active-cluster configured,
// config.ActiveCluster() returns empty and the command must refuse to run.
func TestNewTestCmd_NoClusterError(t *testing.T) {
	d := Deps{
		Verbose:    func() bool { return false },
		TaskRunner: taskrunner.NewTestTaskRunner(nil),
	}

	cmd := NewTestCmd(d)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("Execute() = nil, want an error when no cluster is specified")
	}
	if !strings.Contains(err.Error(), "no cluster specified") {
		t.Errorf("error = %q, want it to mention no cluster specified", err.Error())
	}
}
