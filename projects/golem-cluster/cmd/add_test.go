package cmd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

const (
	vegaName           = "vega"
	vegaCtx            = "admin@vega"
	argName            = "--" + flagName
	argKubeContext     = "--" + flagKubeContext
	argRegistries      = "--" + flagRegistries
	argSetActive       = "--" + flagSetActive
	argNonInteractive  = "--" + flagNonInteractive
	errInvalidRegistry = "invalid registry"
)

func (fx *fixture) cluster(t *testing.T, name string) (config.Cluster, string) {
	t.Helper()
	f, err := config.Load(fx.env[ident.EnvConfigDir])
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.Cluster(name)
	if err != nil {
		t.Fatal(err)
	}
	return c, f.Active()
}

func TestAdd(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		useErr     error
		wantRegs   []string
		wantActive string
		wantUsed   []string
		wantOut    string
		wantStderr string
	}{
		{name: "without activating", wantActive: stagingName, wantOut: "Registries:    (none)"},
		{name: "with registries", args: []string{argRegistries, testReg + "," + testReg + ",reg:5000"},
			wantRegs: []string{testReg, "reg:5000"}, wantActive: stagingName, wantOut: testReg + ", reg:5000"},
		{name: "activating", args: []string{argSetActive}, wantActive: vegaName, wantUsed: []string{vegaCtx},
			wantOut: "Switched kubectl context"},
		{name: "kubectl failure is only a warning", args: []string{argSetActive}, useErr: errors.New("no kubectl"),
			wantActive: vegaName, wantUsed: []string{vegaCtx}, wantStderr: "no kubectl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, baseConfig)
			fx.kube.useErr = tt.useErr
			args := append([]string{cmdAdd, argNonInteractive, argName, vegaName, argKubeContext, " " + vegaCtx}, tt.args...)

			out, stderr, err := fx.run(args...)
			assertOutcome(t, err, "")
			fx.assertVega(t, tt.wantRegs, tt.wantActive)
			if !slices.Equal(fx.kube.used, tt.wantUsed) {
				t.Errorf("kubectl switches = %v, want %v", fx.kube.used, tt.wantUsed)
			}
			assertOutput(t, out, []string{tt.wantOut}, nil)
			assertOutput(t, stderr, []string{tt.wantStderr}, nil)
			assertOutput(t, fx.config(t), []string{"# keep me"}, nil)
		})
	}
}

// assertVega checks the entry the add tests create.
func (fx *fixture) assertVega(t *testing.T, registries []string, wantActive string) {
	t.Helper()
	c, active := fx.cluster(t, vegaName)
	if c.KubeContext != vegaCtx || !slices.Equal(c.Registries, registries) || active != wantActive {
		t.Errorf("cluster = %+v, active = %q", c, active)
	}
}

func TestAddFailures(t *testing.T) {
	complete := []string{argName, vegaName, argKubeContext, vegaCtx}
	tests := []struct {
		name    string
		config  string
		args    []string
		wantErr string
	}{
		{name: "missing both", config: baseConfig, args: []string{argNonInteractive},
			wantErr: "cluster name and kube context are required in non-interactive mode: pass --name and --kube-context"},
		{name: "missing context without a terminal", config: baseConfig, args: []string{argName, vegaName},
			wantErr: "kube context is required in non-interactive mode: pass --kube-context"},
		{name: "invalid name", config: baseConfig, args: []string{argName, "bad/name"}, wantErr: "invalid cluster name"},
		{name: errInvalidRegistry, config: baseConfig, args: []string{argRegistries, "../../etc"}, wantErr: errInvalidRegistry},
		{name: "duplicate", config: baseConfig, args: []string{argName, "Staging", argKubeContext, "c"}, wantErr: "already exists"},
		{name: "unreadable config", config: brokenConfig, args: complete, wantErr: errParseYAML},
		{name: "positional", config: baseConfig, args: []string{"vega"}, wantErr: "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, tt.config)
			_, _, err := fx.run(append([]string{cmdAdd}, tt.args...)...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if fx.config(t) != tt.config {
				t.Errorf("config changed:\n%s", fx.config(t))
			}
		})
	}
}

// The wizard can stay open for a long time, so the file is read again before it
// is written.
func TestAddKeepsEditsMadeDuringTheWizard(t *testing.T) {
	fx := newFixture(t, baseConfig)
	fx.interactive(t)
	fx.app.runForm = func(context.Context, *huh.Form) error {
		other := newFixture(t, "")
		other.env = fx.env
		_, _, err := fx.run(cmdDelete, "bare")
		return err
	}
	if _, _, err := fx.run(cmdAdd, argName, vegaName, argKubeContext, vegaCtx, "--set-active=false"); err != nil {
		t.Fatalf("error = %v", err)
	}
	if got := fx.config(t); strings.Contains(got, "bare") || !strings.Contains(got, vegaName) {
		t.Errorf("config:\n%s", got)
	}
}

func TestAddWriteFailures(t *testing.T) {
	tests := []struct {
		name    string
		during  string
		wantErr string
	}{
		{name: "config breaks during the wizard", during: brokenConfig, wantErr: "failed to update config"},
		{name: "clusters becomes a list", during: "clusters: [a]\n", wantErr: errNotAMapping},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, baseConfig)
			fx.interactive(t)
			fx.app.runForm = func(context.Context, *huh.Form) error { return writeFile(fx.path, tt.during) }
			_, _, err := fx.run(cmdAdd, argName, vegaName, argKubeContext, vegaCtx)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestAddWizard(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		answers    []string
		wantRegs   []string
		wantActive string
	}{
		{name: "prompts for everything", answers: []string{vegaName, vegaCtx, testReg + ", " + testReg, "y"},
			wantRegs: []string{testReg}, wantActive: vegaName},
		{name: "empty registries, not active", answers: []string{vegaName, vegaCtx, "", "n"}, wantActive: stagingName},
		{name: "flags skip their prompts", args: []string{argName, vegaName, argKubeContext, vegaCtx, argRegistries, testReg, "--set-active=false"},
			wantRegs: []string{testReg}, wantActive: stagingName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, baseConfig)
			fx.interactive(t, tt.answers...)
			if _, _, err := fx.run(append([]string{cmdAdd}, tt.args...)...); err != nil {
				t.Fatalf("error = %v", err)
			}
			fx.assertVega(t, tt.wantRegs, tt.wantActive)
		})
	}
}

func TestAddWizardPromptErrors(t *testing.T) {
	errPrompt := errors.New("prompt aborted")
	tests := []struct {
		name   string
		args   []string
		failAt int
	}{
		{name: "name", failAt: 1},
		{name: "kube context", failAt: 2},
		{name: "registries", failAt: 3},
		{name: "confirmation", args: []string{argName, vegaName, argKubeContext, vegaCtx, argRegistries, testReg}, failAt: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, baseConfig)
			fx.interactive(t)
			calls := 0
			fx.app.runForm = func(context.Context, *huh.Form) error {
				calls++
				if calls == tt.failAt {
					return errPrompt
				}
				return nil
			}
			if _, _, err := fx.run(append([]string{cmdAdd}, tt.args...)...); !errors.Is(err, errPrompt) {
				t.Errorf("error = %v", err)
			}
			if fx.config(t) != baseConfig {
				t.Error("config changed")
			}
		})
	}
}

func TestPromptValidators(t *testing.T) {
	tests := []struct {
		name    string
		fn      func(string) error
		in      string
		wantErr bool
	}{
		{name: "name ok", fn: validateNameInput, in: " vega "},
		{name: "name bad", fn: validateNameInput, in: "-bad", wantErr: true},
		{name: "context ok", fn: validateKubeContextInput, in: vegaCtx},
		{name: "context empty", fn: validateKubeContextInput, in: "  ", wantErr: true},
		{name: "registries empty", fn: validateRegistryInput, in: ""},
		{name: "registries ok", fn: validateRegistryInput, in: testReg + ", reg:5000"},
		{name: "registries bad", fn: validateRegistryInput, in: testReg + ", bad/path", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.fn(tt.in); (err != nil) != tt.wantErr {
				t.Errorf("validator(%q) error = %v", tt.in, err)
			}
		})
	}
}
