package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

const (
	bareName        = "bare"
	missingName     = "missing"
	noClusters      = "clusters: {}\n"
	stateAligned    = "aligned"
	stateDrifted    = "drifted"
	labelRegistries = "Registries:"
)

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o644) }

func assertOutcome(t *testing.T, err error, wantErr string) {
	t.Helper()
	if wantErr == "" {
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("error = %v, want %q", err, wantErr)
	}
}

func assertOutput(t *testing.T, got string, want, wantNone []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("output %q does not contain %q", got, w)
		}
	}
	for _, w := range wantNone {
		if strings.Contains(got, w) {
			t.Errorf("output %q must not contain %q", got, w)
		}
	}
}

func TestDelete(t *testing.T) {
	tests := []struct {
		name     string
		config   string
		target   string
		wantOut  []string
		wantNone []string
		wantErr  string
	}{
		{name: "leaves the kube context", config: baseConfig, target: stagingName,
			wantOut: []string{`Removed "staging"`, "kubectl config delete-context " + stagingCtx}},
		{name: caseNoContext, config: baseConfig, target: bareName, wantOut: []string{`Removed "bare"`},
			wantNone: []string{"delete-context"}},
		{name: "unknown", config: baseConfig, target: missingName, wantErr: errNotDefined},
		{name: "unreadable config", config: brokenConfig, target: stagingName, wantErr: errParseYAML},
		{name: "unwritable result", config: "clusters:\n  a: &x {}\n  b: *x\n", target: "a", wantErr: "would not load"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, tt.config)
			out, _, err := fx.run(cmdDelete, tt.target)
			assertOutcome(t, err, tt.wantErr)
			assertOutput(t, out, tt.wantOut, tt.wantNone)
			if len(fx.kube.used) != 0 {
				t.Errorf("kubectl was run: %v", fx.kube.used)
			}
		})
	}
}

func TestSwitch(t *testing.T) {
	tests := []struct {
		name       string
		config     string
		target     string
		useErr     error
		wantErr    string
		wantActive string
		wantUsed   []string
	}{
		{name: "both halves", config: baseConfig, target: "PROD", wantActive: prodName, wantUsed: []string{"prod-ctx"}},
		{name: "kubectl failure persists nothing", config: baseConfig, target: prodName,
			useErr: errors.New("no context exists"), wantErr: "no context exists", wantActive: stagingName, wantUsed: []string{"prod-ctx"}},
		{name: caseNoContext, config: baseConfig, target: bareName, wantErr: errNoContext, wantActive: stagingName},
		{name: "unknown cluster", config: baseConfig, target: missingName, wantErr: "valid clusters are bare, prod, staging", wantActive: stagingName},
		{name: "broken entry", config: "active-cluster: staging\nclusters:\n  x: hello\n", target: "x", wantErr: errNotAMapping, wantActive: stagingName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, tt.config)
			fx.kube.useErr = tt.useErr
			out, _, err := fx.run(cmdSwitch, tt.target)
			assertOutcome(t, err, tt.wantErr)
			if !slices.Equal(fx.kube.used, tt.wantUsed) {
				t.Errorf("kubectl switches = %v, want %v", fx.kube.used, tt.wantUsed)
			}
			if !strings.Contains(fx.config(t), "active-cluster: "+tt.wantActive+"\n") {
				t.Errorf("active-cluster is not %q:\n%s", tt.wantActive, fx.config(t))
			}
			if got := strings.Contains(out, "Active cluster set to"); got != (tt.wantErr == "") {
				t.Errorf("success printed = %v:\n%s", got, out)
			}
		})
	}
}

// The fallible half goes first, so a failure has written nothing.
func TestSwitchRunsKubectlBeforeWriting(t *testing.T) {
	fx := newFixture(t, baseConfig)
	var atSwitch string
	fx.kube.onUse = func() { atSwitch = fx.config(t) }
	if _, _, err := fx.run(cmdSwitch, prodName); err != nil {
		t.Fatal(err)
	}
	if atSwitch != baseConfig {
		t.Errorf("config was written before kubectl ran:\n%s", atSwitch)
	}
}

func TestSwitchPersistFailure(t *testing.T) {
	fx := newFixture(t, baseConfig)
	if err := os.Chmod(fx.path, 0o444); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := fx.run(cmdSwitch, prodName)
	assertOutcome(t, err, "could not persist active-cluster")
	assertOutput(t, stderr, []string{`kubectl context is now "prod-ctx"`}, nil)
	assertOutput(t, out, nil, []string{"Active cluster set to"})
}

func TestSwitchUnreadableConfig(t *testing.T) {
	_, _, err := newFixture(t, brokenConfig).run(cmdSwitch, prodName)
	assertOutcome(t, err, errParseYAML)
}

func TestShow(t *testing.T) {
	tests := []struct {
		name     string
		config   string
		args     []string
		current  string
		want     []string
		wantNone []string
		wantWarn bool
		wantErr  string
	}{
		{name: "active", config: baseConfig, current: stagingCtx,
			want: []string{"Cluster: staging\n", "  Kube Context:  staging-ctx\n", "  " + labelRegistries + "    " + testReg + "\n"}},
		{name: "secrets are not printed", config: baseConfig, args: []string{prodName},
			want:     []string{"  S3 Bucket:     data\n", "  S3 Region:     eu-west-1\n"},
			wantNone: []string{"AKIAEXAMPLE", "s3cr3t", labelRegistries}},
		{name: "active drifted warns", config: baseConfig, current: otherCtx, wantWarn: true},
		{name: "explicit active drifted warns", config: baseConfig, args: []string{"STAGING"}, current: otherCtx, wantWarn: true},
		{name: "non-active drifted is silent", config: baseConfig, args: []string{prodName}, current: otherCtx},
		{name: errNoActive, config: noClusters, wantErr: errNoActive},
		{name: "unknown", config: baseConfig, args: []string{missingName}, wantErr: errNotDefined},
		{name: caseNoContext, config: baseConfig, args: []string{bareName}, wantErr: errNoContext},
		{name: "unreadable config", config: brokenConfig, wantErr: errParseYAML},
		{name: "too many arguments", config: baseConfig, args: []string{"a", "b"}, wantErr: "accepts at most"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t, tt.config)
			fx.kube.current = tt.current
			out, stderr, err := fx.run(append([]string{cmdShow}, tt.args...)...)
			assertOutcome(t, err, tt.wantErr)
			assertOutput(t, out, tt.want, append(tt.wantNone, "Warning"))
			if got := strings.Contains(stderr, "Warning:") && strings.Contains(strings.ToLower(stderr), "gol cluster switch staging"); got != tt.wantWarn {
				t.Errorf("warning = %v, want %v: %q", got, tt.wantWarn, stderr)
			}
		})
	}
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name       string
		config     string
		args       []string
		current    string
		currentErr error
		wantErr    string
		want       statusReport
	}{
		{name: stateAligned, config: baseConfig, current: stagingCtx,
			want: statusReport{Cluster: stagingName, ExpectedContext: stagingCtx, CurrentContext: stagingCtx, State: stateAligned, Aligned: true}},
		{name: "not applicable", config: baseConfig, args: []string{bareName},
			want: statusReport{Cluster: bareName, State: "not-applicable"}},
		{name: stateDrifted, config: baseConfig, current: otherCtx, wantErr: "does not match",
			want: statusReport{Cluster: stagingName, ExpectedContext: stagingCtx, CurrentContext: otherCtx, State: stateDrifted,
				Remedy: "run: gol cluster switch staging (or: kubectl config use-context staging-ctx)"}},
		{name: "unknown fails closed", config: baseConfig, currentErr: errors.New("kubectl is not installed"),
			wantErr: "could not determine the kubectl current-context for cluster \"staging\" (expected \"staging-ctx\"): kubectl is not installed",
			want:    statusReport{Cluster: stagingName, ExpectedContext: stagingCtx, State: "unknown"}},
		{name: errNoActive, config: noClusters, wantErr: errNoActive,
			want: statusReport{State: stateNoActiveCluster}},
		{name: "undefined cluster", config: baseConfig, args: []string{"nope"}, wantErr: errNotDefined,
			want: statusReport{Cluster: "nope", State: "unknown"}},
	}
	for _, tt := range tests {
		for _, asJSON := range []bool{false, true} {
			t.Run(tt.name+map[bool]string{false: "/human", true: "/json"}[asJSON], func(t *testing.T) {
				fx := newFixture(t, tt.config)
				fx.kube.current, fx.kube.currentErr = tt.current, tt.currentErr
				args := append([]string{cmdStatus}, tt.args...)
				if asJSON {
					out, _, err := fx.run(append(args, "--json")...)
					assertOutcome(t, err, tt.wantErr)
					assertStatusJSON(t, out, tt.want)
					return
				}
				out, _, err := fx.run(args...)
				assertOutcome(t, err, tt.wantErr)
				assertStatusText(t, out, tt.want)
			})
		}
	}
}

func assertStatusText(t *testing.T, out string, want statusReport) {
	t.Helper()
	lines := []string{"State:            " + want.State, "Cluster:          " + want.Cluster}
	if want.Remedy != "" {
		lines = append(lines, "Remedy:           "+want.Remedy)
	}
	assertOutput(t, out, lines, nil)
}

// assertStatusJSON pins the schema: every key is always present.
func assertStatusJSON(t *testing.T, out string, want statusReport) {
	t.Helper()
	var raw map[string]any
	var got statusReport
	if err := errors.Join(json.Unmarshal([]byte(out), &raw), json.Unmarshal([]byte(out), &got)); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	keys := []string{ident.Plugin, "expected_context", "current_context", "state", "aligned", "remedy", "error"}
	for _, k := range keys {
		if _, ok := raw[k]; !ok {
			t.Errorf("JSON is missing %q: %s", k, out)
		}
	}
	if len(raw) != len(keys) {
		t.Errorf("JSON has %d keys: %s", len(raw), out)
	}
	got.Error = ""
	if got != want {
		t.Errorf("report = %+v, want %+v", got, want)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestStatusFailures(t *testing.T) {
	t.Run("write failure", func(t *testing.T) {
		root := newRootCmd(newFixture(t, baseConfig).app)
		root.SetOut(failingWriter{})
		root.SetErr(failingWriter{})
		root.SetArgs([]string{cmdStatus, "--json"})
		assertOutcome(t, root.Execute(), "writing cluster status JSON")
	})
	t.Run("unreadable config", func(t *testing.T) {
		_, _, err := newFixture(t, brokenConfig).run(cmdStatus)
		assertOutcome(t, err, errParseYAML)
	})
}
