package builder

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
)

// stubLocalImages makes exactly the given references present locally.
func stubLocalImages(t *testing.T, present ...string) {
	t.Helper()
	prev := localImageExists
	set := map[string]bool{}
	for _, ref := range present {
		set[ref] = true
	}
	localImageExists = func(ref string) bool { return set[ref] }
	t.Cleanup(func() { localImageExists = prev })
}

func TestLocalDefaultImage(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"default go", DefaultGoBuildImage, "localhost/build-go:1-latest"},
		{"default helm", DefaultHelmBuildImage, "localhost/golem-helm-build:1-latest"},
		{"foreign image unchanged", "docker.io/library/golang:1.27", "docker.io/library/golang:1.27"},
		{"already local unchanged", "localhost/build-go:1-latest", "localhost/build-go:1-latest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LocalDefaultImage(tt.in); got != tt.want {
				t.Errorf("LocalDefaultImage(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestResolveDefaultImage(t *testing.T) {
	const localGo = "localhost/build-go:1-latest"
	tests := []struct {
		name     string
		registry string
		present  []string
		in, want string
	}{
		{"published when nothing local", "", nil, DefaultGoBuildImage, DefaultGoBuildImage},
		{"local copy preferred", "", []string{localGo}, DefaultGoBuildImage, localGo},
		{"other local image ignored", "", []string{"localhost/build-maven:1-latest"}, DefaultGoBuildImage, DefaultGoBuildImage},
		{"pull registry wins over local", testPullRegistry, []string{localGo}, DefaultGoBuildImage, testPullRegistry + "/duplicateguid/golem/build-go:1-latest"},
		{"foreign image never probed", "", []string{"localhost/golang:1.27"}, "docker.io/library/golang:1.27", "docker.io/library/golang:1.27"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPullRegistry(t, tt.registry)
			stubLocalImages(t, tt.present...)
			if got := ResolveDefaultImage(tt.in); got != tt.want {
				t.Errorf("ResolveDefaultImage(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestEffectivePullPolicy(t *testing.T) {
	tests := []struct {
		name, image, policy, want string
	}{
		{"local always becomes missing", "localhost/build-go:1-latest", PullPolicyAlways, PullPolicyMissing},
		{"local never kept", "localhost/build-go:1-latest", PullPolicyNever, PullPolicyNever},
		{"local missing kept", "localhost/build-go:1-latest", PullPolicyMissing, PullPolicyMissing},
		{"registry always kept", DefaultGoBuildImage, PullPolicyAlways, PullPolicyAlways},
		{"localhost port is a registry", "localhost:5000/build-go:1-latest", PullPolicyAlways, PullPolicyAlways},
		{"bare name kept", "golang:1.27", PullPolicyAlways, PullPolicyAlways},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EffectivePullPolicy(tt.image, tt.policy); got != tt.want {
				t.Errorf("EffectivePullPolicy(%q, %q) = %q, want %q", tt.image, tt.policy, got, tt.want)
			}
		})
	}
}

func TestResolveDefaultImageCIAndLogging(t *testing.T) {
	const localGo = "localhost/build-go:1-latest"
	tests := []struct {
		name, ci, want string
		wantLogged     bool
	}{
		{"outside CI swaps and says so", "", localGo, true},
		{"CI false swaps and says so", "false", localGo, true},
		{"CI keeps the published image", "true", DefaultGoBuildImage, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPullRegistry(t, "")
			stubLocalImages(t, localGo)
			t.Setenv("CI", tt.ci)
			var out bytes.Buffer
			log.SetOutput(&out)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })

			if got := ResolveDefaultImage(DefaultGoBuildImage); got != tt.want {
				t.Errorf("ResolveDefaultImage = %q, want %q", got, tt.want)
			}
			logged := out.String()
			named := strings.Contains(logged, localGo) && strings.Contains(logged, DefaultGoBuildImage) &&
				strings.Contains(logged, "--build-image")
			if named != tt.wantLogged || (!tt.wantLogged && logged != "") {
				t.Errorf("unexpected log output (want logged=%v): %q", tt.wantLogged, logged)
			}
		})
	}
}

// TestBuildOptionsUseLocalDefaultImage proves every language builder resolves
// its default through the local-image escape and pulls it with "missing".
func TestBuildOptionsUseLocalDefaultImage(t *testing.T) {
	setPullRegistry(t, "")
	tests := []struct {
		name    string
		resolve func() (image, policy string)
		def     string
	}{
		{"go", func() (string, string) {
			o := GoBuildOptions{}
			o.resolveGoDefaults()
			return o.BuildImage, o.PullPolicy
		}, DefaultGoBuildImage},
		{"dotnet", func() (string, string) {
			o := DotnetBuildOptions{}
			o.resolveDotnetDefaults()
			return o.BuildImage, o.PullPolicy
		}, DefaultDotnetBuildImage},
		{"java", func() (string, string) {
			o := JavaBuildOptions{}
			o.resolveJavaDefaults()
			return o.BuildImage, o.PullPolicy
		}, DefaultJavaBuildImage},
		{"python", func() (string, string) {
			o := PythonBuildOptions{}
			o.resolvePythonDefaults()
			return o.BuildImage, o.PullPolicy
		}, DefaultPythonBuildImage},
		{"pnpm", func() (string, string) {
			o := PnpmBuildOptions{}
			o.resolvePnpmDefaults()
			return o.BuildImage, o.PullPolicy
		}, DefaultPnpmBuildImage},
		{"blood", func() (string, string) {
			o := BloodBuildOptions{}
			o.resolveBloodDefaults()
			return o.BuildImage, o.PullPolicy
		}, DefaultBloodBuildImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local := LocalDefaultImage(tt.def)
			stubLocalImages(t, local)
			image, policy := tt.resolve()
			if image != local || policy != PullPolicyMissing {
				t.Errorf("got (%q, %q), want (%q, %q)", image, policy, local, PullPolicyMissing)
			}
		})
	}
	t.Run("helm", func(t *testing.T) {
		local := LocalDefaultImage(DefaultHelmBuildImage)
		stubLocalImages(t, local)
		if got := ResolveHelmBuildImage(""); got != local {
			t.Errorf("ResolveHelmBuildImage(\"\") = %q, want %q", got, local)
		}
	})
}

func TestLocalImageExistsRunsDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if realLocalImageExists("localhost/does-not-exist:0") {
		t.Error("localImageExists reported an image with no docker binary on PATH")
	}
}
