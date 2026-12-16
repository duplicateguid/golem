package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"charm.land/fang/v2"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
)

const concurrentAdds = 20

func TestConcurrentCommandsLoseNothing(t *testing.T) {
	fx := newFixture(t, baseConfig)
	var wg sync.WaitGroup
	errs := make([]error, concurrentAdds+1)
	for i := range concurrentAdds {
		wg.Go(func() {
			name := fmt.Sprintf("c%02d", i)
			_, _, errs[i] = fx.run(cmdAdd, argName, name, argKubeContext, name)
		})
	}
	wg.Go(func() { _, _, errs[concurrentAdds] = fx.run(cmdDelete, bareName) })
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("errors = %v", err)
	}
	f, err := config.Load(filepath.Dir(fx.path))
	if err != nil {
		t.Fatal(err)
	}
	// staging, prod and the added ones; bare is gone.
	if got := len(f.Names()); got != concurrentAdds+2 {
		t.Errorf("%d clusters, want %d: %v", got, concurrentAdds+2, f.Names())
	}
}

func TestMutatingCommandsFailWhenTheConfigCannotBeLocked(t *testing.T) {
	tests := [][]string{
		{cmdAdd, argName, "vega", argKubeContext, "v"},
		{cmdDelete, bareName},
		{cmdSwitch, prodName},
	}
	for _, args := range tests {
		t.Run(args[0], func(t *testing.T) {
			fx := newFixture(t, baseConfig)
			if err := os.Mkdir(fx.path+".lock", 0o700); err != nil {
				t.Fatal(err)
			}
			_, _, err := fx.run(args...)
			assertOutcome(t, err, "locking ")
			if fx.config(t) != baseConfig || len(fx.kube.used) != 0 {
				t.Errorf("something changed: %v\n%s", fx.kube.used, fx.config(t))
			}
		})
	}
}

func TestAddStoresTheNameInLowerCase(t *testing.T) {
	fx := newFixture(t, baseConfig)
	out, _, err := fx.run(cmdAdd, argName, "Vega", argKubeContext, "v", argSetActive)
	assertOutcome(t, err, "")
	assertOutput(t, out, []string{`Active cluster set to "vega"`}, []string{"Vega"})
	assertOutput(t, fx.config(t), []string{"  vega:\n", "active-cluster: vega\n"}, []string{"Vega"})
}

// The host forwards its own root flags with a plugin's arguments.
func TestHostFlagsAreAccepted(t *testing.T) {
	forwarded := []string{"-v", "--verbose", "--no-sudo", "--no-sudo=false", "--prerelease-name=alpha",
		"--fail-on-drift", "--skip-preflight"}
	for _, args := range [][]string{
		append([]string{cmdShow}, forwarded...),
		append(forwarded, cmdStatus, stagingName),
		{cmdSwitch, "--prerelease-name", "alpha", prodName},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, _, err := newFixture(t, baseConfig).run(args...)
			assertOutcome(t, err, "")
		})
	}
}

// --config after `cluster` does not reach GOLEM_CONFIG_DIR, so ignoring it
// would edit the wrong file.
func TestConfigFlagSelectsTheFile(t *testing.T) {
	for _, position := range []string{"before", "after"} {
		t.Run(position, func(t *testing.T) {
			fx, other := newFixture(t, baseConfig), newFixture(t, baseConfig)
			args := []string{"--config", filepath.Dir(other.path)}
			if position == "before" {
				args = append(args, cmdDelete, bareName)
			} else {
				args = append([]string{cmdDelete, bareName}, args...)
			}
			_, _, err := fx.run(args...)
			assertOutcome(t, err, "")
			if fx.config(t) != baseConfig {
				t.Error("the default config changed")
			}
			assertOutput(t, other.config(t), nil, []string{"bare:"})
		})
	}
}

func TestErrorsAreRenderedVerbatim(t *testing.T) {
	const message = "cluster \"x\" is broken:\n\n    run `gol cluster switch x`"
	tests := []struct {
		name string
		err  error
		hint bool
	}{
		{name: "failure", err: errors.New(message)},
		{name: "usage", err: exitError{errors.New(message), errUsage}, hint: true},
		{name: "unknown subcommand", err: exitError{errors.New(message), errUnknownSubcommand}, hint: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			renderError(&out, fang.Styles{}, tt.err)
			// Lipgloss pads each line of a block to a common width.
			lines := strings.Split(out.String(), "\n")
			for i := range lines {
				lines[i] = strings.TrimRight(lines[i], " ")
			}
			got := strings.Join(lines, "\n")
			if !strings.Contains(got, message+"\n") {
				t.Errorf("message was rewritten:\n%q", got)
			}
			if strings.Contains(got, "for usage.") != tt.hint {
				t.Errorf("usage hint = %v, want %v:\n%s", !tt.hint, tt.hint, got)
			}
		})
	}
}

func TestExecuteRendersErrorsVerbatim(t *testing.T) {
	root := newRootCmd(newFixture(t, baseConfig).app)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{cmdShow, missingName})
	if got := execute(root, "1.2.3"); got != exitFailed {
		t.Fatalf("exit = %d", got)
	}
	assertOutput(t, out.String(), []string{`cluster "missing" is not defined`}, []string{`Cluster "missing"`})
}
