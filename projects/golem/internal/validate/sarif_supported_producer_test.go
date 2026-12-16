package validate

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// TestWarnOnUnsupportedProducer pins the SBOM-producer warning against syft's
// supported MINIMUM: a producer at or above it is silent, and one that
// is unknown, below it or unparseable is warned about, naming the range so the
// reader can see what was expected.
func TestWarnOnUnsupportedProducer(t *testing.T) {
	syft, ok := toolreq.Lookup("syft")
	if !ok {
		t.Fatal("core declares no syft requirement")
	}
	tests := []struct {
		name        string
		syftVersion string
		wantWarn    bool
		want        []string
	}{
		{name: "the minimum is silent", syftVersion: syft.Min},
		{name: "a later version is silent", syftVersion: "1.99.3"},
		{name: "an unknown producer warns", syftVersion: unknownVersion, wantWarn: true,
			want: []string{"app.json", "does not record which syft produced it", syft.Range()}},
		{name: "a newer major is silent: there is no upper bound", syftVersion: "2.0.0"},
		{name: "below the minimum warns", syftVersion: "0.1.0", wantWarn: true,
			want: []string{"app.json", "syft 0.1.0", "below", syft.Range()}},
		{name: "an unparseable version warns", syftVersion: "not-a-version", wantWarn: true,
			want: []string{"unrecognised syft version \"not-a-version\"", syft.Range()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)

			warnOnUnsupportedProducer("/repo/artifacts/sboms/app.json", tt.syftVersion, syft)

			got := logs()
			if !tt.wantWarn {
				if got != "" {
					t.Errorf("logged %q, want nothing for syft %s", got, tt.syftVersion)
				}
				return
			}
			if !strings.Contains(got, "WARN") {
				t.Errorf("logged %q, want a warning", got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("warning %q lacks %q", got, want)
				}
			}
			if strings.Contains(got, "/repo/artifacts") {
				t.Errorf("warning %q names the full path, want only the SBOM's file name", got)
			}
		})
	}
}
