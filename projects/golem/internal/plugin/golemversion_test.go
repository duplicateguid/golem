package plugin

import (
	"strings"
	"testing"
)

// validTarget is a manifest that passes Validate, apart from its golem target.
func validTarget(major int, golemVersion string) *PluginManifest {
	return &PluginManifest{
		APIVersion: SupportedAPIVersion, Name: "tool", Version: "1.0.0",
		ShortDescription: "A tool", Command: "tool", Examples: []string{"gol tool"},
		GolemMajor: major, GolemVersion: golemVersion,
	}
}

func TestValidateGolemTarget(t *testing.T) {
	cases := []struct {
		name    string
		major   int
		version string
		wantErr string
	}{
		{name: "major only", major: 1},
		{name: "range only", version: ">=1.2.0 <2.0.0"},
		{name: "both", major: 1, version: "^1.2"},
		{name: "neither", wantErr: fieldGolemMajor},
		{name: "negative major with range", major: -1, version: "^1", wantErr: fieldGolemMajor},
		{name: "bad range", major: 1, version: "one", wantErr: fieldGolemVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validTarget(tc.major, tc.version).Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Validate() = %v, want an error naming %s", err, tc.wantErr)
			}
		})
	}
}

func TestGolemRangeAndWarnings(t *testing.T) {
	cases := []struct {
		name      string
		major     int
		version   string
		wantRange string
		wantOK    bool
		warns     bool
	}{
		{name: "major", major: 2, wantRange: ">=2.0.0-0 <3.0.0-0", wantOK: true},
		{name: "range wins", major: 1, version: "^1.4", wantRange: "^1.4", wantOK: true},
		{name: "major outside range", major: 2, version: "^1.4", wantRange: "^1.4", wantOK: true, warns: true},
		{name: "unparsable range", major: 1, version: "nope"},
		{name: "none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := validTarget(tc.major, tc.version)
			r, ok := m.GolemRange()
			if ok != tc.wantOK || (ok && r.String() != tc.wantRange) {
				t.Errorf("GolemRange() = %q, %v; want %q, %v", r, ok, tc.wantRange, tc.wantOK)
			}
			if got := len(m.Warnings()) > 0; got != tc.warns {
				t.Errorf("Warnings() = %v, want warnings %v", m.Warnings(), tc.warns)
			}
		})
	}
}

func TestCompatibilityAndIncompatibilities(t *testing.T) {
	cases := []struct {
		name    string
		m       *PluginManifest
		running string
		want    string
	}{
		{name: "in range", m: validTarget(0, "^1.2"), running: "1.3.0", want: CompatCompatible},
		{name: "below range", m: validTarget(0, "^1.2"), running: "1.1.0", want: CompatIncompatible},
		{name: "major", m: validTarget(2, ""), running: "v1.0.0", want: CompatIncompatible},
		{name: "dev build", m: validTarget(1, ""), running: "dev", want: CompatUnknown},
		{name: "no range", m: validTarget(0, ""), running: "1.0.0", want: CompatUnknown},
		{name: "nil manifest", running: "1.0.0", want: CompatUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := Compatibility(tc.m, tc.running); got != tc.want {
				t.Errorf("Compatibility() = %s, want %s", got, tc.want)
			}
			found := Incompatibilities([]*DiscoveredPlugin{nil, {Manifest: tc.m}}, tc.running)
			if (len(found) == 1) != (tc.want == CompatIncompatible) {
				t.Errorf("Incompatibilities() = %+v", found)
			}
		})
	}
}
