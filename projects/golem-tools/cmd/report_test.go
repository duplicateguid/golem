package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
)

func TestPrintConfigReportShowsSkippedRegistries(t *testing.T) {
	const (
		cfgReason = "config registry left alone"
		polReason = "policy registry left alone"
		quiet     = "already present"
	)
	var out bytes.Buffer
	a := &app{}
	a.printConfigReport(&out, ui.Styler{}, globalcfg.Report{
		Packages: []globalcfg.Change{{Name: "cli/cli", Action: globalcfg.Untouched}},
		Registries: []globalcfg.Change{
			{Name: "standard", Action: globalcfg.Untouched, Reason: quiet},
			{Name: "mine", Action: globalcfg.Skipped, Reason: cfgReason},
		},
		Policy: []globalcfg.Change{{Name: "mine", Action: globalcfg.Skipped, Reason: polReason}},
	})
	got := out.String()
	for _, want := range []string{cfgReason, polReason} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, quiet) {
		t.Errorf("report shows an untouched registry:\n%s", got)
	}
}
