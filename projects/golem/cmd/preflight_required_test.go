package cmd

import (
	"io"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// TestEveryMandatoryPluginHasAnOperationCheck: preflight's plugin check says
// nothing about an absent mandatory plugin (spec §6.9), so each one needs an
// operation whose check does.
func TestEveryMandatoryPluginHasAnOperationCheck(t *testing.T) {
	needs := map[string]toolreq.Operation{
		"semver": toolreq.OpVersion,
	}
	origDir, origTools := pluginDirFn, toolCheckFn
	t.Cleanup(func() { pluginDirFn, toolCheckFn = origDir, origTools })
	dir := t.TempDir()
	pluginDirFn = func() string { return dir }
	toolCheckFn = func(bool, []toolreq.Operation, io.Writer) error { return nil }

	for _, req := range plugin.MandatoryPlugins() {
		op, ok := needs[req.Name]
		if !ok {
			t.Errorf("mandatory plugin %q has no operation check: add one to scopedToolChecks that "+
				"reports its absence, and list the operation here", req.Name)
			continue
		}
		err := scopedToolChecks(false, true, []toolreq.Operation{op})
		if want := "gol plugin install " + req.Name; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("checks of %s with %q absent = %v, want an error holding %q: add an operation "+
				"check that reports its absence", op, req.Name, err, want)
		}
	}
}
