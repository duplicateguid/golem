package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
)

// writeConfigAndInit writes body to <tmp>/config.yaml and runs InitConfig
// against that temp dir, honoring the CI read-only-filesystem guardrail.
func writeConfigAndInit(t *testing.T, body string) {
	t.Helper()
	resetViper()
	tmp := t.TempDir()
	configDir = filepath.Join(tmp, "golem")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	if body != "" {
		cfg := filepath.Join(configDir, "config.yaml")
		if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}
	}
	InitConfig()
}

func TestPreflightCacheTTL(t *testing.T) {
	tests := []struct {
		name string
		body string
		want time.Duration
	}{
		{name: "default when unset", body: "", want: DefaultPreflightCacheTTL},
		{name: "valid override", body: "preflight:\n  cacheTTL: 1h\n", want: time.Hour},
		{name: "valid minutes", body: "preflight:\n  cacheTTL: 90m\n", want: 90 * time.Minute},
		{name: "invalid falls back to default", body: "preflight:\n  cacheTTL: notaduration\n", want: DefaultPreflightCacheTTL},
		{name: "empty string falls back to default", body: "preflight:\n  cacheTTL: \"\"\n", want: DefaultPreflightCacheTTL},
		{name: "zero falls back to default", body: "preflight:\n  cacheTTL: 0s\n", want: DefaultPreflightCacheTTL},
		{name: "negative falls back to default", body: "preflight:\n  cacheTTL: -5h\n", want: DefaultPreflightCacheTTL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeConfigAndInit(t, tt.body)
			if got := PreflightCacheTTL(); got != tt.want {
				t.Fatalf("PreflightCacheTTL() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPreflightFailOnDrift(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "default when unset", body: "", want: false},
		{name: "explicit true", body: "preflight:\n  failOnDrift: true\n", want: true},
		{name: "explicit false", body: "preflight:\n  failOnDrift: false\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeConfigAndInit(t, tt.body)
			if got := PreflightFailOnDrift(); got != tt.want {
				t.Fatalf("PreflightFailOnDrift() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPreflightDefaults_NoConfigLoaded verifies the getters return sane
// defaults even when InitConfig has never run (viper empty).
func TestPreflightDefaults_NoConfigLoaded(t *testing.T) {
	viper.Reset()
	if got := PreflightCacheTTL(); got != DefaultPreflightCacheTTL {
		t.Fatalf("PreflightCacheTTL() = %v, want %v", got, DefaultPreflightCacheTTL)
	}
	if PreflightFailOnDrift() != DefaultPreflightFailOnDrift {
		t.Fatalf("PreflightFailOnDrift() = %v, want %v", PreflightFailOnDrift(), DefaultPreflightFailOnDrift)
	}
}
