package install

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
)

type installRecorder struct{ events []string }

func (r *installRecorder) Start(s Step) { r.events = append(r.events, "start "+s.String()) }
func (r *installRecorder) Finish(s Step, o Outcome) {
	state := "done"
	switch {
	case o.Err != nil:
		state = "failed"
	case o.Skipped:
		state = "skipped"
	}
	r.events = append(r.events, state+" "+s.String())
}

func (r *installRecorder) state(s Step) string {
	for i := len(r.events) - 1; i >= 0; i-- {
		if before, ok := strings.CutSuffix(r.events[i], " "+s.String()); ok && before != "start" {
			return before
		}
	}
	return ""
}

type engineCase struct {
	name string
	// aqua is the `-v` output of an aqua on PATH; "" bootstraps one.
	aqua string
	// exported sets AQUA_GLOBAL_CONFIG, AQUA_POLICY_CONFIG and puts aqua's
	// bin dir on PATH.
	exported   bool
	observed   *Observations
	onPath     []string // binaries LookPath finds
	userConfig string   // pre-existing global config; "" = none
	// settings is aqua's own settings file; "" = none.
	settings string
	// wantNoLine is a shell line that must not be printed.
	wantNoLine string
	installErr error
	wantErr    string
	wantStates map[Step]string
	// wantActions maps package names to the merge's action.
	wantActions map[string]globalcfg.Action
	wantInstall bool
	wantLines   int
	wantNote    string
}

// engineObserved: gh missing, yq below its minimum, privtool in range.
var engineObserved = &Observations{Available: true, Tools: map[string]Observation{
	"gh": {Min: "2.60.0"}, "yq": {Found: "4.30.0", Min: "4.35.0"}, "privtool": {Found: "1.3.0", Min: "1.0.0"}}}

func TestEngineInstall(t *testing.T) {
	cases := []engineCase{
		{name: "fresh machine: bootstrap aqua, create the config, print every shell line", observed: engineObserved,
			wantStates:  map[Step]string{StepAqua: "done", StepConfig: "done", StepPackages: "done"},
			wantActions: map[string]globalcfg.Action{"cli/cli": globalcfg.Added, "mikefarah/yq": globalcfg.Added, "privtool": globalcfg.Untouched},
			wantInstall: true, wantLines: 3},
		{name: "existing aqua and exported env: bump a pin below the minimum, print nothing", aqua: "aqua version 2.66.1", exported: true,
			observed: engineObserved, userConfig: "packages:\n  - name: cli/cli@v2.10.0 # mine\n  - name: other/tool@v1.0.0\n",
			wantActions: map[string]globalcfg.Action{"cli/cli": globalcfg.Bumped, "mikefarah/yq": globalcfg.Added, "privtool": globalcfg.Untouched},
			wantInstall: true, wantStates: map[Step]string{StepAqua: "done"}},
		{name: "aqua below the minimum stops before any file is written", aqua: "aqua version 2.40.0", observed: engineObserved,
			wantErr: "aqua update-aqua", wantStates: map[Step]string{StepAqua: "failed", StepConfig: ""}},
		{name: "core unavailable: tools on PATH are left alone", aqua: "aqua version 2.66.1", observed: &Observations{}, onPath: []string{"gh"},
			wantActions: map[string]globalcfg.Action{"cli/cli": globalcfg.Untouched, "mikefarah/yq": globalcfg.Added, "privtool": globalcfg.Added},
			wantInstall: true, wantLines: 3, wantNote: "report is unavailable"},
		{name: "aqua install fails after the merge", aqua: "aqua version 2.66.1", observed: engineObserved, installErr: errors.New("exit status 1"),
			wantErr: "aqua install: exit status 1", wantInstall: true,
			wantActions: map[string]globalcfg.Action{"cli/cli": globalcfg.Added},
			wantStates:  map[Step]string{StepPackages: "failed"}},
		{name: "a conflicting golem registry stops the merge", aqua: "aqua version 2.66.1", observed: engineObserved,
			userConfig: "registries:\n  - name: golem\n    type: local\n    path: other.yaml\n",
			wantErr:    "registry \"golem\" already exists", wantStates: map[Step]string{StepConfig: "failed", StepPackages: ""}},
		{name: "a settings file naming another global config gets a note and no conflicting export",
			aqua: "aqua version 2.66.1", observed: engineObserved, settings: "global_config: /mine/aqua.yaml\n", wantInstall: true,
			wantLines: 1, wantNote: "policy then moves beside that global config", wantNoLine: "export AQUA_POLICY_CONFIG="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runEngineCase(t, tc) })
	}
}

type engineFixture struct {
	engine *Engine
	fake   *installFake
	rec    *installRecorder
	root   string
	cfg    string
	vars   map[string]string
}

func installWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newEngineFixture(t *testing.T, tc engineCase) engineFixture {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "data", "aquaproj-aqua")
	cfg := filepath.Join(home, ".config", "aquaproj-aqua", "aqua.yaml")
	vars := map[string]string{"HOME": home, "XDG_DATA_HOME": filepath.Join(home, "data"), "PATH": "/usr/bin", "SHELL": "/bin/bash", "GOOS": "plan9"}
	fake := &installFake{root: root, installerMake: true, installErr: tc.installErr, ghToken: "gho_derived"}
	path := map[string]string{"gh": "/usr/bin/gh"}
	for _, b := range tc.onPath {
		path[b] = "/usr/bin/" + b
	}
	if tc.aqua != "" {
		bin := filepath.Join(t.TempDir(), aquaCommand)
		installWriteExec(t, bin)
		fake.setVersion(bin, tc.aqua)
		path[aquaCommand] = bin
	}
	if tc.exported {
		vars["AQUA_GLOBAL_CONFIG"] = cfg + ":" + filepath.Join(home, "team.yaml")
		vars["AQUA_POLICY_CONFIG"] = filepath.Join(home, "policy.yaml")
		vars["PATH"] = filepath.Join(root, "bin") + ":/usr/bin"
	}
	opts := Options{Home: home, Shell: vars["SHELL"], StateDir: filepath.Join(home, "state", "golem")}
	if tc.settings != "" {
		installWriteFile(t, filepath.Join(home, ".config", "aquaproj-aqua", "config.yaml"), tc.settings)
	}
	if tc.userConfig != "" {
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg, []byte(tc.userConfig), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := installManifest(t)
	env := installTestEnv(vars, path)
	rec := &installRecorder{}
	e := &Engine{Manifest: m, Run: fake, Env: env, Output: io.Discard, Reporter: rec, Observed: *tc.observed,
		Options: opts,
		Aqua: Aqua{Version: m.AquaVersion, MinVersion: m.AquaMinVersion, Run: fake, Env: env, HTTPGet: installOKGet,
			Output: io.Discard, InstallerSHA256: installFakeDigest}}
	return engineFixture{engine: e, fake: fake, rec: rec, root: root, cfg: cfg, vars: vars}
}

func runEngineCase(t *testing.T, tc engineCase) {
	t.Helper()
	fx := newEngineFixture(t, tc)
	plan, err := ResolvePlan(fx.engine.Manifest, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := fx.engine.Install(context.Background(), plan)
	installRequireErr(t, err, tc.wantErr)
	for step, want := range tc.wantStates {
		if got := fx.rec.state(step); got != want {
			t.Errorf("step %q = %q, want %q (events %v)", step, got, want, fx.rec.events)
		}
	}
	engineCheckActions(t, res.Config, tc.wantActions)
	engineCheckInstall(t, fx, tc.wantInstall)
	if len(res.Shell.Lines) != tc.wantLines {
		t.Errorf("shell lines = %q, want %d", res.Shell.Lines, tc.wantLines)
	}
	for _, line := range res.Shell.Lines {
		if tc.wantNoLine != "" && strings.HasPrefix(line, tc.wantNoLine) {
			t.Errorf("unexpected shell line %q", line)
		}
	}
	if tc.wantNote != "" && !slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, tc.wantNote) }) {
		t.Errorf("notes = %q, want one containing %q", res.Notes, tc.wantNote)
	}
	if tc.wantErr != "" && tc.userConfig == "" && len(tc.wantActions) == 0 {
		if _, err := os.Stat(fx.cfg); err == nil {
			t.Error("a failed install before the merge wrote the global config")
		}
	}
}

func engineCheckActions(t *testing.T, r globalcfg.Report, want map[string]globalcfg.Action) {
	t.Helper()
	for name, action := range want {
		i := slices.IndexFunc(r.Packages, func(c globalcfg.Change) bool { return c.Name == name })
		if i < 0 || r.Packages[i].Action != action {
			t.Errorf("%s: changes %v, want %v", name, r.Packages, action)
		}
	}
	for _, c := range r.Packages {
		if c.Name == "docker/cli" {
			t.Error("docker is check-only and must never reach the merge")
		}
	}
}

// engineCheckInstall checks the one `aqua -c <global config> install` and
// the effective values of the environment it ran with.
func engineCheckInstall(t *testing.T, fx engineFixture, want bool) {
	t.Helper()
	installs := fx.fake.installs()
	if (len(installs) == 1) != want || len(installs) > 1 {
		t.Fatalf("aqua install calls = %d, want %v", len(installs), want)
	}
	if !want {
		return
	}
	c := installs[0]
	if !slices.Equal(c.Args, InstallArgs(fx.cfg)) {
		t.Errorf("args = %v", c.Args)
	}
	wantEnv := map[string]string{"AQUA_ROOT_DIR": fx.root, "AQUA_GLOBAL_CONFIG": fx.cfg, "GITHUB_TOKEN": "",
		"AQUA_POLICY_CONFIG": filepath.Join(filepath.Dir(fx.cfg), globalcfg.PolicyFile), "AQUA_GITHUB_TOKEN": "gho_derived", "GOOS": "plan9", "AQUA_CONFIG": ""}
	if v, ok := fx.vars["AQUA_GLOBAL_CONFIG"]; ok {
		wantEnv["AQUA_GLOBAL_CONFIG"], wantEnv["AQUA_POLICY_CONFIG"] = v, fx.vars["AQUA_POLICY_CONFIG"]
	}
	for k, w := range wantEnv {
		if got := installEnvValue(c.Env, k); got != w {
			t.Errorf("effective %s = %q, want %q", k, got, w)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(fx.cfg), globalcfg.RegistryFile)); err != nil {
		t.Errorf("the Golem registry was not written beside the config: %v", err)
	}
}

// TestSettingsGlobalConfigTwoRuns follows the printed instructions: the
// re-run exports only AQUA_GLOBAL_CONFIG, and must not trip over the first
// run's registry.
func TestSettingsGlobalConfigTwoRuns(t *testing.T) {
	tc := engineCase{aqua: "aqua version 2.66.1", observed: engineObserved, wantInstall: true}
	tc.settings = "global_config: " + filepath.Join(t.TempDir(), "mine", "aqua.yaml") + "\n"
	fx := newEngineFixture(t, tc)
	mine := strings.TrimSpace(strings.TrimPrefix(tc.settings, "global_config:"))
	plan, err := ResolvePlan(fx.engine.Manifest, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.engine.Install(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	fx.vars["AQUA_GLOBAL_CONFIG"] = mine
	if _, err := fx.engine.Install(context.Background(), plan); err != nil {
		t.Fatalf("re-run after following the note: %v", err)
	}
}

func TestEngineRejects(t *testing.T) {
	m := installManifest(t)
	plan, err := ResolvePlan(m, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	unlock, err := lockFile(LockFile(state))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	env := installTestEnv(map[string]string{}, nil)
	cases := []struct {
		name    string
		engine  *Engine
		plan    Plan
		wantErr string
	}{
		{name: "empty plan", engine: &Engine{}, wantErr: ErrEmptySelection.Error()},
		{name: "no state dir", engine: &Engine{}, plan: plan, wantErr: "state dir is unknown"},
		{name: "another install holds the lock", engine: &Engine{Options: Options{StateDir: state}}, plan: plan, wantErr: "another `gol tools install`"},
		{name: "no home for the global config", engine: &Engine{Env: env, Options: Options{StateDir: t.TempDir()}}, plan: plan, wantErr: "cannot locate the aqua global config"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.engine.Install(context.Background(), tc.plan)
			installRequireErr(t, err, tc.wantErr)
		})
	}
}

func TestPrivateTokenNote(t *testing.T) {
	m := installManifest(t)
	plan, err := ResolvePlan(m, Selection{Names: []string{"privtool"}})
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	env := installTestEnv(map[string]string{"HOME": home}, nil)
	fake := &installFake{}
	e := &Engine{Manifest: m, Run: fake, Env: env, Observed: *engineObserved, Options: Options{Home: home}}
	st, err := e.newRunState(context.Background(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(st.result.Notes, func(n string) bool { return strings.Contains(n, "privtool download from a private repository") }) {
		t.Errorf("notes = %q", st.result.Notes)
	}
}
