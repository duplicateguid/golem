package deploy

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// The deploy surface resolves a target once and then feeds two consumers that
// historically disagreed about what "resolved" meant: the plan path validated
// and did not resolve, the deploy path resolved and did not validate. The tests
// in this file drive both consumers over one shared table so a future change
// that fixes one and forgets the other cannot pass.
//
// Every case runs the real cobra command. Reading the helm argv a real
// invocation produces is the only way to answer "does this guard actually run",
// as opposed to "does this guard exist".

// targetChart is the single chart every case installs.
const targetChart = "my-chart"

// otherChart exists only so the known-chart set has more than one member, which
// is what makes the "known charts:" enumeration in an error message meaningful.
const otherChart = "second-chart"

// targetFixture describes the on-disk and in-config world one case runs in.
type targetFixture struct {
	// clusters are the clusters defined in config.yaml, by name.
	clusters map[string]*config.ClusterConfig
	// activeCluster is the active-cluster setting.
	activeCluster string
	// profileDirs are profile directory names created with an override file
	// for targetChart, under chart-overrides/<profileCluster>/.
	profileDirs []string
	// emptyProfileDirs are profile directory names created with no files at
	// all, under chart-overrides/<profileCluster>/.
	emptyProfileDirs []string
	// profileCluster is the cluster whose override tree the directories above
	// are created under. Empty means activeCluster.
	profileCluster string
}

// devCluster and prodCluster are the two ordinary, fully configured clusters.
func devCluster() *config.ClusterConfig {
	return &config.ClusterConfig{
		Registries:  []string{"dev-registry:5000"},
		KubeContext: "dev-admin@kubernetes",
	}
}

func prodCluster() *config.ClusterConfig {
	return &config.ClusterConfig{
		Registries:  []string{"prod-registry:5000"},
		KubeContext: "prod-admin@prod",
	}
}

// twoClusters is the ordinary configuration: two clusters, both complete.
func twoClusters() map[string]*config.ClusterConfig {
	return map[string]*config.ClusterConfig{"dev": devCluster(), "prod": prodCluster()}
}

// isolateHome redirects every ambient path a failing-first run could reach into
// throwaway directories, and asserts the redirection took.
//
// The assertion is the point. A failing-first run executes the *unfixed* code,
// so any argument it can reach must be disposable; a t.Setenv that silently did
// not apply would leave the real home directory in scope for code that is known
// to be wrong about which target it acts on.
func isolateHome(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("KUBECONFIG", filepath.Join(home, "kubeconfig"))

	got, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("os.UserHomeDir() failed after redirection: %v", err)
	}
	if got != home {
		t.Fatalf("HOME redirection did not take: os.UserHomeDir() = %q, want %q", got, home)
	}
}

// buildTargetRepo materialises the fixture in a throwaway repo root and returns
// it. Nothing outside the returned directory is written.
func buildTargetRepo(t *testing.T, fx targetFixture) string {
	t.Helper()

	root := t.TempDir()
	for _, chart := range []string{targetChart, otherChart} {
		if err := os.MkdirAll(filepath.Join(root, layout.DefaultHelmCharts, chart), 0o755); err != nil {
			t.Fatalf("creating chart dir %s: %v", chart, err)
		}
	}

	overrideCluster := fx.profileCluster
	if overrideCluster == "" {
		overrideCluster = fx.activeCluster
	}
	for _, name := range fx.profileDirs {
		writeProfileFile(t, root, overrideCluster, name, targetChart)
	}
	for _, name := range fx.emptyProfileDirs {
		dir := filepath.Join(root, filepath.FromSlash(chartprofile.Dir(overrideCluster, name)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("creating empty profile dir %s: %v", name, err)
		}
	}
	return root
}

// stubTargetWorld points every package-level indirection at the fixture, so a
// case reads its clusters from the table rather than from the machine.
func stubTargetWorld(t *testing.T, root string, fx targetFixture) {
	t.Helper()

	lookup := func(name string) (*config.ClusterConfig, error) {
		if cfg, ok := fx.clusters[name]; ok {
			return cfg, nil
		}
		// Mirrors config.GetCluster's wording for an undefined cluster, which
		// is the message the deploy path is required to produce.
		return nil, &undefinedClusterError{name: name}
	}

	t.Cleanup(stubGuard(&configGetCluster, lookup))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return fx.activeCluster }))
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return root, nil }))
	t.Cleanup(stubGuard(&scOsGetwd, func() (string, error) { return root, nil }))
	t.Cleanup(stubGuard(&deps, hcTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)))
}

// undefinedClusterError reproduces config.GetCluster's undefined-cluster error
// without needing a real config file on disk.
type undefinedClusterError struct{ name string }

func (e *undefinedClusterError) Error() string {
	return "cluster \"" + e.name + "\" is not defined in /scratch/config.yaml — add a clusters." + e.name + " section"
}

// runDeployChart executes the real 'gol deploy chart' command and returns the
// helm argv it produced together with the command's error.
//
// The helm binary is never invoked: scExecCommand is replaced by a recorder.
// Nothing here can reach a cluster.
func runDeployChart(t *testing.T, root string, fx targetFixture, extraArgs ...string) ([]string, error) {
	t.Helper()

	stubTargetWorld(t, root, fx)

	var captured []string
	t.Cleanup(stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		captured = append([]string{name}, args...)
		return exec.Command("echo", "mock")
	}))

	cmd := NewDeployCmd(deps)
	cmd.SetArgs(append([]string{"chart", targetChart}, extraArgs...))
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	return captured, err
}

// runDeployPlanCmd executes the real 'gol deploy chart --plan' command and
// returns its rendered plan together with the command's error.
func runDeployPlanCmd(t *testing.T, root string, fx targetFixture, extraArgs ...string) (string, error) {
	t.Helper()

	stubTargetWorld(t, root, fx)

	var out bytes.Buffer
	t.Cleanup(stubGuard(&ejectWriter, io.Writer(&out)))

	cmd := NewDeployCmd(deps)
	cmd.SetArgs(append([]string{"chart", targetChart, "--plan"}, extraArgs...))
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	return out.String(), err
}

// kubeContextArg returns the value of the --kube-context argument in a captured
// helm argv, and whether the flag was present at all.
func kubeContextArg(args []string) (string, bool) {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--kube-context" {
			return args[i+1], true
		}
	}
	return "", false
}

// TestChartInstallTargetsResolvedClusterNotAmbientContext covers installing into the resolved cluster.
//
// helm resolves its target from the ambient kubeconfig unless --kube-context is
// passed, so the argument's presence is the whole of "which cluster does this
// install actually reach". The defect was that it was gated on
// Flags().Changed("cluster") — a question about the *user*, not about the
// *state* — while PersistentPreRunE had already defaulted the cluster from
// active-cluster, which does not set the Changed bit.
//
// The two rows that omit --cluster are the ones that failed: they resolve a
// cluster, select that cluster's override files, and then send helm nowhere in
// particular. The assertion is on the exact context name rather than on the
// flag's presence, because a --kube-context naming the wrong cluster is the
// same wrong-target write with a different spelling.
func TestChartInstallTargetsResolvedClusterNotAmbientContext(t *testing.T) {
	tests := []struct {
		name            string
		clusterFlag     string
		activeCluster   string
		wantKubeContext string
		wantValuesFrom  string
	}{
		{
			name:            "explicit --cluster naming a defined cluster",
			clusterFlag:     "dev",
			activeCluster:   "dev",
			wantKubeContext: "dev-admin@kubernetes",
			wantValuesFrom:  "dev",
		},
		{
			name:            "no --cluster, resolved from active-cluster",
			clusterFlag:     "",
			activeCluster:   "dev",
			wantKubeContext: "dev-admin@kubernetes",
			wantValuesFrom:  "dev",
		},
		{
			name:            "explicit --cluster differing from active-cluster",
			clusterFlag:     "prod",
			activeCluster:   "dev",
			wantKubeContext: "prod-admin@prod",
			wantValuesFrom:  "prod",
		},
		{
			name:            "no --cluster, active-cluster switched away from the ambient context",
			clusterFlag:     "",
			activeCluster:   "prod",
			wantKubeContext: "prod-admin@prod",
			wantValuesFrom:  "prod",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)

			fx := targetFixture{
				clusters:       twoClusters(),
				activeCluster:  tt.activeCluster,
				profileDirs:    []string{chartprofile.DefaultProfile},
				profileCluster: tt.wantValuesFrom,
			}
			root := buildTargetRepo(t, fx)

			var args []string
			if tt.clusterFlag != "" {
				args = append(args, "--cluster", tt.clusterFlag)
			}

			helmArgs, err := runDeployChart(t, root, fx, args...)
			if err != nil {
				t.Fatalf("deploy chart failed: %v", err)
			}

			got, present := kubeContextArg(helmArgs)
			if !present {
				t.Fatalf("helm received no --kube-context, so the install targets whatever the ambient "+
					"kubeconfig selects rather than %q\n  argv: %v", tt.wantKubeContext, helmArgs)
			}
			if got != tt.wantKubeContext {
				t.Errorf("--kube-context = %q, want %q\n  argv: %v", got, tt.wantKubeContext, helmArgs)
			}

			// The override files and the API target must name the same
			// cluster. Disagreement between them is the wrong-target write:
			// one cluster's values installed onto another cluster.
			wantValues := chartprofile.Dir(tt.wantValuesFrom, chartprofile.DefaultProfile) + "/" +
				chartprofile.FileName(targetChart)
			values := valuesArgs(helmArgs)
			if len(values) != 1 || values[0] != wantValues {
				t.Errorf("override files = %v, want exactly [%s]", values, wantValues)
			}
		})
	}
}

// TestChartInstallRefusesClusterWithNoKubeContext covers a neighbouring case
// that the issue does not name: a cluster that is defined but carries no
// kube-context.
//
// Appending an empty --kube-context would make helm fall back to the ambient
// context, which installs into the wrong cluster; omitting the argument does
// the same thing more quietly. Neither is acceptable, so the install is
// refused before helm is invoked at all.
func TestChartInstallRefusesClusterWithNoKubeContext(t *testing.T) {
	isolateHome(t)

	fx := targetFixture{
		clusters: map[string]*config.ClusterConfig{
			"headless": {Registries: []string{"reg:5000"}},
		},
		activeCluster:  "headless",
		profileDirs:    []string{chartprofile.DefaultProfile},
		profileCluster: "headless",
	}
	root := buildTargetRepo(t, fx)

	helmArgs, err := runDeployChart(t, root, fx, "--cluster", "headless")
	if err == nil {
		t.Fatalf("expected an error for a cluster with no kube-context; helm argv was %v", helmArgs)
	}
	if !strings.Contains(err.Error(), "no kube-context") {
		t.Fatalf("error should name the missing kube-context, got: %v", err)
	}
	if len(helmArgs) != 0 {
		t.Errorf("helm must not be invoked when the target cannot be determined; argv: %v", helmArgs)
	}
}

// TestDeployTargetNeighbourhood is the plan-versus-deploy table.
//
// Both are cases where the two paths disagree about the same
// command line, so every row asserts *both*. wantDeployErr and wantPlanErr are
// substrings of the error each path must produce, and an empty string means
// that path must succeed. A row where the two differ is a row where previewing
// a command changes what it means.
func TestDeployTargetNeighbourhood(t *testing.T) {
	tests := []struct {
		name          string
		fixture       targetFixture
		args          []string
		wantDeployErr string
		wantPlanErr   string
	}{
		{
			name: "cluster that does not exist",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{chartprofile.DefaultProfile},
				profileCluster: "dev",
			},
			args:          []string{"--cluster", "nosuchcluster"},
			wantDeployErr: `cluster "nosuchcluster" is not defined`,
			wantPlanErr:   `cluster "nosuchcluster" is not defined`,
		},
		{
			name: "cluster that does not exist, with a profile that does",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{chartprofile.DefaultProfile, "qa"},
				profileCluster: "dev",
			},
			args: []string{"--cluster", "nosuchcluster", "--profile", "qa"},
			// The cluster is the fault and the profile is correct, so the
			// cluster error must preempt the profile error on both paths.
			// Blaming the profile sends the user to create a directory named
			// after their own typo.
			wantDeployErr: `cluster "nosuchcluster" is not defined`,
			wantPlanErr:   `cluster "nosuchcluster" is not defined`,
		},
		{
			name: "cluster defined with no kube-context",
			fixture: targetFixture{
				clusters: map[string]*config.ClusterConfig{
					"headless": {Registries: []string{"reg:5000"}},
				},
				activeCluster:  "headless",
				profileDirs:    []string{chartprofile.DefaultProfile},
				profileCluster: "headless",
			},
			args:          []string{"--cluster", "headless"},
			wantDeployErr: "no kube-context",
			wantPlanErr:   "",
		},
		{
			name: "cluster naming a defined cluster",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{chartprofile.DefaultProfile},
				profileCluster: "dev",
			},
			args: []string{"--cluster", "dev"},
		},
		{
			name: "no profile flag",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{chartprofile.DefaultProfile},
				profileCluster: "dev",
			},
			args: []string{"--cluster", "dev"},
		},
		{
			name: "profile that does not exist",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{chartprofile.DefaultProfile, "qa"},
				profileCluster: "dev",
			},
			args:          []string{"--cluster", "dev", "--profile", "qa-typo"},
			wantDeployErr: `profile "qa-typo" not found for cluster "dev"`,
			wantPlanErr:   `profile "qa-typo" not found for cluster "dev"`,
		},
		{
			name: "profile that exists but is empty",
			fixture: targetFixture{
				clusters:         twoClusters(),
				activeCluster:    "dev",
				profileDirs:      []string{chartprofile.DefaultProfile},
				emptyProfileDirs: []string{"hollow"},
				profileCluster:   "dev",
			},
			args:          []string{"--cluster", "dev", "--profile", "hollow"},
			wantDeployErr: `profile "hollow" for cluster "dev" contains no override file`,
			wantPlanErr:   `profile "hollow" for cluster "dev" contains no override file`,
		},
		{
			name: "profile that exists",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{chartprofile.DefaultProfile, "qa"},
				profileCluster: "dev",
			},
			args: []string{"--cluster", "dev", "--profile", "qa"},
		},
		{
			name: "profile with no default layer beneath it",
			fixture: targetFixture{
				clusters:       twoClusters(),
				activeCluster:  "dev",
				profileDirs:    []string{"qa"},
				profileCluster: "dev",
			},
			args: []string{"--cluster", "dev", "--profile", "qa"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			root := buildTargetRepo(t, tt.fixture)

			t.Run("deploy", func(t *testing.T) {
				helmArgs, err := runDeployChart(t, root, tt.fixture, tt.args...)
				assertTargetErr(t, "deploy", err, tt.wantDeployErr)
				if tt.wantDeployErr != "" && len(helmArgs) != 0 {
					t.Errorf("the error must precede every helm invocation; argv: %v", helmArgs)
				}
			})

			t.Run("plan", func(t *testing.T) {
				_, err := runDeployPlanCmd(t, root, tt.fixture, tt.args...)
				assertTargetErr(t, "plan", err, tt.wantPlanErr)
			})
		})
	}
}

// TestProfileDifferingOnlyByCaseIsRejected covers the case-variant neighbour of
// that case separately, because it can only be asserted on a case-sensitive
// filesystem: where "QA" and "qa" name the same directory, a case variant is
// not a missing profile and there is nothing to reject.
//
// Probing the filesystem rather than the OS keeps the skip honest — a
// case-insensitive volume mounted on Linux would otherwise produce a confident
// assertion about a condition that does not hold there.
func TestProfileDifferingOnlyByCaseIsRejected(t *testing.T) {
	isolateHome(t)

	fx := targetFixture{
		clusters:       twoClusters(),
		activeCluster:  "dev",
		profileDirs:    []string{chartprofile.DefaultProfile, "qa"},
		profileCluster: "dev",
	}
	root := buildTargetRepo(t, fx)

	if !caseSensitiveFS(t, root) {
		t.Skip("filesystem is case-insensitive: a case variant names the same profile directory")
	}

	helmArgs, err := runDeployChart(t, root, fx, "--cluster", "dev", "--profile", "QA")
	if err == nil {
		t.Fatalf("expected profile %q to be rejected; helm argv was %v", "QA", helmArgs)
	}
	if !strings.Contains(err.Error(), `profile "QA" not found for cluster "dev"`) {
		t.Fatalf("error should name the profile that was asked for, got: %v", err)
	}
	// The enumeration is the part that makes the error actionable: it is how
	// the user discovers the profile really is spelled "qa".
	if !strings.Contains(err.Error(), "available:") || !strings.Contains(err.Error(), "qa") {
		t.Errorf("error should enumerate the profiles that do exist, got: %v", err)
	}
}

// caseSensitiveFS reports whether dir lives on a case-sensitive filesystem.
func caseSensitiveFS(t *testing.T, dir string) bool {
	t.Helper()
	probe := filepath.Join(dir, "casEProbe")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		t.Fatalf("writing case probe: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(probe) })
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	return err != nil
}

// assertTargetErr checks one path's outcome against the expected substring,
// naming the path so a divergence reads as "plan says X, deploy says Y".
//
// It asserts the specific message rather than merely that something failed: an
// error for an unrelated reason would otherwise satisfy the test while proving
// nothing about the guard under examination.
func assertTargetErr(t *testing.T, path string, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("%s path: unexpected error: %v", path, err)
		}
		return
	}
	if err == nil {
		t.Fatalf("%s path: expected an error containing %q, got success", path, want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("%s path: error = %q, want it to contain %q", path, err.Error(), want)
	}
}
