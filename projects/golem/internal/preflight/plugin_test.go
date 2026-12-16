package preflight

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// req is a terse constructor for a mandatory-looking requirement in tests.
func req(name, repo string) plugin.PluginRequirement {
	return plugin.PluginRequirement{Name: name, Repo: repo, Mandatory: true}
}

// TestPluginCheck_Reporting drives the reporting layer through the pluginCheckFn
// seam: it feeds a crafted report and asserts the emitted lines and severity
// prefix for both CI and local modes. Classification itself is owned and tested
// by plugin.CheckPlugins, so the compiled-in registry (empty in F0) is bypassed
// via the seam.
func TestPluginCheck_Reporting(t *testing.T) {
	tests := []struct {
		name       string
		report     plugin.PluginReport
		ci         bool
		wantSubstr []string // every substring must appear on stderr
		wantEmpty  bool     // stderr must be empty
	}{
		{
			name:      "no findings is silent (local)",
			report:    plugin.PluginReport{},
			ci:        false,
			wantEmpty: true,
		},
		{
			name:      "no findings is silent (CI)",
			report:    plugin.PluginReport{},
			ci:        true,
			wantEmpty: true,
		},
		{
			name:       "missing mandatory nags with install instruction (local)",
			report:     plugin.PluginReport{Missing: []plugin.PluginRequirement{req("generate", "duplicateguid/golem-generate")}},
			ci:         false,
			wantSubstr: []string{"⚠️", `"generate"`, "not installed", "gol plugin install duplicateguid/golem-generate"},
		},
		{
			name:       "missing mandatory warns in CI",
			report:     plugin.PluginReport{Missing: []plugin.PluginRequirement{req("generate", "duplicateguid/golem-generate")}},
			ci:         true,
			wantSubstr: []string{"warning: ", `"generate"`, "gol plugin install duplicateguid/golem-generate"},
		},
		{
			name:       "missing mandatory without repo falls back to name",
			report:     plugin.PluginReport{Missing: []plugin.PluginRequirement{req("eject", "")}},
			ci:         false,
			wantSubstr: []string{"gol plugin install eject"},
		},
		{
			name:       "disabled mandatory is a distinct not-re-enabled warning",
			report:     plugin.PluginReport{Disabled: []plugin.PluginRequirement{req("update", "duplicateguid/golem-update")}},
			ci:         false,
			wantSubstr: []string{`"update"`, "disabled", "gol plugin enable update", "not re-enabled automatically"},
		},
		{
			name:       "recommended-only warning is surfaced verbatim (local)",
			report:     plugin.PluginReport{Warnings: []string{`recommended plugin "lint" is not installed`}},
			ci:         false,
			wantSubstr: []string{"⚠️", `recommended plugin "lint" is not installed`},
		},
		{
			name:       "recommended-only warning is surfaced in CI",
			report:     plugin.PluginReport{Warnings: []string{`recommended plugin "lint" is not installed`}},
			ci:         true,
			wantSubstr: []string{"warning: ", `recommended plugin "lint" is not installed`},
		},
		{
			name: "combined findings each get a line",
			report: plugin.PluginReport{
				Missing:  []plugin.PluginRequirement{req("generate", "duplicateguid/golem-generate")},
				Disabled: []plugin.PluginRequirement{req("update", "duplicateguid/golem-update")},
				Warnings: []string{`recommended plugin "lint" is installed but disabled`},
			},
			ci:         true,
			wantSubstr: []string{"gol plugin install duplicateguid/golem-generate", "gol plugin enable update", `recommended plugin "lint" is installed but disabled`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Non-empty registry so discovery runs; discovery result is
			// ignored because the classifier seam returns a crafted report.
			swapVar(t, &pluginRequirementCountFn, func() int { return 1 })
			discovered := false
			swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) {
				discovered = true
				return nil, nil
			})
			swapVar(t, &pluginCheckFn, func([]*plugin.DiscoveredPlugin) plugin.PluginReport {
				return tc.report
			})

			var stderr bytes.Buffer
			c := PluginCheck{CI: tc.ci, PluginDir: "/does/not/matter", Stderr: &stderr}
			if err := c.Check(); err != nil {
				t.Fatalf("Check() = %v, want nil (report-only)", err)
			}
			if !discovered {
				t.Fatal("discovery seam was not invoked on the non-empty-registry path")
			}

			got := stderr.String()
			if tc.wantEmpty {
				if got != "" {
					t.Fatalf("stderr = %q, want empty", got)
				}
				return
			}
			for _, want := range tc.wantSubstr {
				if !strings.Contains(got, want) {
					t.Errorf("stderr = %q, want it to contain %q", got, want)
				}
			}
		})
	}
}

// TestPluginCheck_EmptyRegistryShortCircuits asserts that with no requirements
// registered the check discovers nothing and prints nothing — zero output and
// zero filesystem traversal beyond normal discovery.
func TestPluginCheck_EmptyRegistryShortCircuits(t *testing.T) {
	swapVar(t, &pluginRequirementCountFn, func() int { return 0 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) {
		t.Fatal("discovery ran despite an empty requirement registry")
		return nil, nil
	})

	var stderr bytes.Buffer
	c := PluginCheck{PluginDir: t.TempDir(), Stderr: &stderr}
	if err := c.Check(); err != nil {
		t.Fatalf("Check() = %v, want nil", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

// TestPluginCheck_GolemMajorWarnsOnly asserts the report-only golemMajor
// comparison: a plugin whose targeted Golem major differs from the CLI
// major is warned about (never failed), a matching plugin is silent, and the
// comparison runs even with an empty requirement registry as long as a CLI major
// is supplied.
func TestPluginCheck_GolemMajorWarnsOnly(t *testing.T) {
	discovered := []*plugin.DiscoveredPlugin{
		{Manifest: &plugin.PluginManifest{Name: "match", Version: "1.0.0", GolemMajor: 5}},
		{Manifest: &plugin.PluginManifest{Name: "stale", Version: "0.9.0", GolemMajor: 4}},
	}

	tests := []struct {
		name         string
		cliMajor     int
		ci           bool
		wantContains []string
		wantSilent   bool
	}{
		{name: "mismatch warns local", cliMajor: 5, ci: false, wantContains: []string{"⚠️", `"stale"`, "targets Golem major 4", "major 5", "report-only"}},
		{name: "mismatch warns CI severity", cliMajor: 5, ci: true, wantContains: []string{"warning: ", `"stale"`, "targets Golem major 4"}},
		{name: "unknown cli major disables comparison", cliMajor: 0, wantSilent: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Empty registry: only the golemMajor comparison can produce output.
			swapVar(t, &pluginRequirementCountFn, func() int { return 0 })
			swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) {
				return discovered, nil
			})

			var stderr bytes.Buffer
			err := PluginCheck{CI: tt.ci, CLIMajor: tt.cliMajor, PluginDir: t.TempDir(), Stderr: &stderr}.Check()
			if err != nil {
				t.Fatalf("Check() = %v, want nil (golemMajor is report-only)", err)
			}
			if tt.wantSilent && stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
				}
			}
			// The matching plugin must never be named.
			if strings.Contains(stderr.String(), `"match"`) {
				t.Errorf("stderr = %q, must not warn about the compatible plugin", stderr.String())
			}
		})
	}
}

// TestPluginCheck_RealDiscovery exercises the real plugin.Discover seam against
// plugin directories constructed under t.TempDir(). With F0's empty registry it
// produces no findings, so it validates that discovery reads the temp dir
// cleanly and reports nothing.
func TestPluginCheck_RealDiscovery(t *testing.T) {
	dir := t.TempDir()
	writeTempPlugin(t, dir, "enabled-plugin", true)
	writeTempPlugin(t, dir, "disabled-plugin", false)

	// Force the non-empty path so discovery actually runs over dir, but keep
	// the real classifier (empty registry ⇒ no findings).
	swapVar(t, &pluginRequirementCountFn, func() int { return 1 })

	var stderr bytes.Buffer
	c := PluginCheck{PluginDir: dir, Stderr: &stderr}
	if err := c.Check(); err != nil {
		t.Fatalf("Check() = %v, want nil", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty (empty registry ⇒ no findings)", stderr.String())
	}
}

// TestPluginCheck_DiscoveryErrorWarnsAndContinues asserts a discovery failure
// is a non-fatal warning: the check still returns nil.
func TestPluginCheck_DiscoveryErrorWarnsAndContinues(t *testing.T) {
	swapVar(t, &pluginRequirementCountFn, func() int { return 1 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) {
		return nil, errors.New("boom")
	})

	var stderr bytes.Buffer
	c := PluginCheck{PluginDir: "/nope", Stderr: &stderr}
	if err := c.Check(); err != nil {
		t.Fatalf("Check() = %v, want nil", err)
	}
	if !strings.Contains(stderr.String(), "plugin verification skipped") {
		t.Fatalf("stderr = %q, want a skip warning", stderr.String())
	}
}

// TestPluginCheck_AsCheckFuncPluggableIntoRun confirms that plugin findings are
// report-only when driven through Run: the run succeeds and writes a stamp even
// though a mandatory plugin is reported missing.
func TestPluginCheck_AsCheckFuncPluggableIntoRun(t *testing.T) {
	neutralizeEnv(t)
	swapVar(t, &pluginRequirementCountFn, func() int { return 1 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) { return nil, nil })
	swapVar(t, &pluginCheckFn, func([]*plugin.DiscoveredPlugin) plugin.PluginReport {
		return plugin.PluginReport{Missing: []plugin.PluginRequirement{req("generate", "duplicateguid/golem")}}
	})

	var stderr bytes.Buffer
	check := PluginCheck{CI: true, Stderr: &stderr}.AsCheckFunc()
	dir := t.TempDir()
	if err := Run(Options{ConfigDir: dir, Check: check, Stderr: &stderr}); err != nil {
		t.Fatalf("Run() = %v, want nil (plugins are report-only)", err)
	}
	// Report-only success must still stamp so the report is throttled by TTL.
	if !IsFresh(dir, 24*time.Hour, Scope{}) {
		t.Error("a report-only plugin check should leave a success stamp")
	}
	if !strings.Contains(stderr.String(), "gol plugin install") {
		t.Errorf("expected the missing-plugin report on stderr, got %q", stderr.String())
	}
}

func TestInstallTarget(t *testing.T) {
	tests := []struct {
		name string
		req  plugin.PluginRequirement
		want string
	}{
		{"repo preferred", plugin.PluginRequirement{Name: "generate", Repo: "duplicateguid/golem"}, "duplicateguid/golem"},
		{"name fallback", plugin.PluginRequirement{Name: "generate"}, "generate"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := installTarget(tc.req); got != tc.want {
				t.Fatalf("installTarget() = %q, want %q", got, tc.want)
			}
		})
	}
}

// writeTempPlugin creates a minimal valid plugin directory named name under
// parent, with the given enabled state, and returns nothing (the caller only
// needs it discoverable).
func writeTempPlugin(t *testing.T, parent, name string, enabled bool) {
	t.Helper()

	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	manifest := &plugin.PluginManifest{
		APIVersion:       plugin.SupportedAPIVersion,
		GolemMajor:       5,
		Name:             name,
		Version:          "1.0.0",
		ShortDescription: name + " plugin",
		Command:          "run.sh",
		Enabled:          &enabled,
	}
	if err := plugin.WriteManifest(filepath.Join(dir, plugin.ManifestFileName), manifest); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}
