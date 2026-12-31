package builder

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// testPullRegistry is the registry host tests configure as registries.pull.
const testPullRegistry = "registry.example.com"

// setPullRegistry configures registries.pull for one test; "" leaves it unset.
func setPullRegistry(t *testing.T, host string) {
	t.Helper()
	viper.Reset()
	if host != "" {
		viper.Set("registries.pull", host)
	}
	t.Cleanup(viper.Reset)
}

// TestDefaultBuildImages holds the default images to their published names,
// with and without a configured pull registry.
func TestDefaultBuildImages(t *testing.T) {
	const ownHost = "ghcr.io/"

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"go", DefaultGoBuildImage, "ghcr.io/duplicateguid/golem/build-go:1-latest"},
		{"maven", DefaultJavaBuildImage, "ghcr.io/duplicateguid/golem/build-maven:1-latest"},
		{"dotnet", DefaultDotnetBuildImage, "ghcr.io/duplicateguid/golem/build-dotnet:1-latest"},
		{"python", DefaultPythonBuildImage, "ghcr.io/duplicateguid/golem/build-python:1-latest"},
		{"blood", DefaultBloodBuildImage, "ghcr.io/duplicateguid/golem/build-blood:1-latest"},
		{"pnpm", DefaultPnpmBuildImage, "ghcr.io/duplicateguid/golem/build-pnpm:1-latest"},
		{"helm", DefaultHelmBuildImage, "ghcr.io/duplicateguid/golem/golem-helm-build:1-latest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("default image = %q, want %q", tt.got, tt.want)
			}

			setPullRegistry(t, "")
			if got := applyPullRegistry(tt.got); got != tt.want {
				t.Errorf("without a pull registry = %q, want %q", got, tt.want)
			}

			setPullRegistry(t, testPullRegistry)
			want := testPullRegistry + "/" + strings.TrimPrefix(tt.want, ownHost)
			if got := applyPullRegistry(tt.got); got != want {
				t.Errorf("with a pull registry = %q, want %q", got, want)
			}
		})
	}
}
