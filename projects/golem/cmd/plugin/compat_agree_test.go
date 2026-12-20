package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
)

// compatManifest is a manifest that gives golemMajor and golemVersion as
// asked, neither when they are empty.
func compatManifest(name, golemMajor, golemVersion string) string {
	text := "apiVersion: golem.udit.ca/v2\nname: " + name + "\nversion: 1.0.0\nshortDescription: probe\n" +
		"examples: [\"gol " + name + "\"]\ncommand: ./bin/run\n"
	if golemMajor != "" {
		text += "golemMajor: " + golemMajor + "\n"
	}
	if golemVersion != "" {
		text += "golemVersion: \"" + golemVersion + "\"\n"
	}
	return text
}

// TestCompatibility_PreflightAndListAgree: start-up compatibility and `gol
// plugin list` give one answer for every way a manifest states the golem
// versions it supports, golemVersion winning over golemMajor (§9.4).
func TestCompatibility_PreflightAndListAgree(t *testing.T) {
	tests := []struct {
		name         string
		golemMajor   string
		golemVersion string
		wantStatus   string
		wantWarned   bool
	}{
		{"golemMajor 2 with golemVersion ^1: the range wins", "2", "^1", "compatible", false},
		{"golemMajor 1 with golemVersion ^2: the range wins", "1", "^2", "incompatible", true},
		{"golemMajor only, another major", "2", "", "incompatible", true},
		{"golemMajor only, this major", "1", "", "compatible", false},
		{"golemVersion only, holds it", "", ">=1.0.0 <2.0.0", "compatible", false},
		{"golemVersion only, does not", "", "^2", "incompatible", true},
		{"neither", "", "", "unknown", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.install(t, clusterPlugin, compatManifest(clusterPlugin, tt.golemMajor, tt.golemVersion))

			list, _, err := runPlugin(t, "", "list", "--json")
			if err != nil {
				t.Fatal(err)
			}
			var entries []struct {
				Name          string `json:"name"`
				Compatibility struct {
					Status string `json:"status"`
				} `json:"compatibility"`
			}
			if err := json.Unmarshal([]byte(list), &entries); err != nil {
				t.Fatal(err)
			}
			status := ""
			for _, entry := range entries {
				if entry.Name == clusterPlugin {
					status = entry.Compatibility.Status
				}
			}
			if status != tt.wantStatus {
				t.Errorf("plugin list compatibility = %q, want %q", status, tt.wantStatus)
			}

			var stderr bytes.Buffer
			check := preflight.PluginCheck{CLIVersion: testGol, PluginDir: config.PluginDir(), Stderr: &stderr}
			if err := check.Check(); err != nil {
				t.Fatal(err)
			}
			warned := strings.Contains(stderr.String(), fmt.Sprintf("plugin %q supports Golem", clusterPlugin))
			if warned != tt.wantWarned {
				t.Errorf("preflight warned = %v, want %v (list says %q); stderr:\n%s", warned, tt.wantWarned, status, stderr.String())
			}
			if warned != (status == "incompatible") {
				t.Errorf("preflight (warned %v) and plugin list (%q) disagree", warned, status)
			}
		})
	}
}
