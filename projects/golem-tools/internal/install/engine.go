package install

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// Step is one phase of an install.
type Step int

// The steps, in order.
const (
	StepAqua Step = iota
	StepConfig
	StepPackages
)

// Steps lists every step in order.
var Steps = []Step{StepAqua, StepConfig, StepPackages}

// String is the step's progress label.
func (s Step) String() string {
	switch s {
	case StepAqua:
		return "Prepare aqua"
	case StepConfig:
		return "Update the aqua global config"
	case StepPackages:
		return "Install packages"
	default:
		return fmt.Sprintf("step(%d)", int(s))
	}
}

// Outcome is how a step ended.
type Outcome struct {
	// Skipped means the step did nothing on purpose; Note says why.
	Skipped bool
	// Note is a one-line detail for the progress display.
	Note string
	// Err is set when the step failed.
	Err error
}

// Reporter receives progress.
type Reporter interface {
	Start(Step)
	Finish(Step, Outcome)
}

// Options tune an install.
type Options struct {
	// Home is the user's home directory.
	Home string
	// Shell is $SHELL.
	Shell string
	// StateDir holds the install lock and the installer download.
	StateDir string
}

// Observation is what golem core saw on PATH for one tool.
type Observation struct {
	// Found is the version of the copy that wins PATH, "" when none.
	Found string
	// Min is core's minimum for the tool, "" when unbounded.
	Min string
}

// Observations are core's view of PATH, keyed by binary.
type Observations struct {
	// Available is false when core's report could not be read; the engine
	// then only knows whether a tool is on PATH, not its version.
	Available bool
	Tools     map[string]Observation
}

// unknownVersion stands for a tool found on PATH whose version core could
// not report.
const unknownVersion = "an unknown version"

// Result summarizes an install.
type Result struct {
	// Aqua is the aqua used.
	Aqua AquaTool
	// Config is the global config merge report.
	Config globalcfg.Report
	// Installed reports that aqua installed the global config's packages.
	Installed bool
	// Shell is the manual shell change still needed.
	Shell ShellSetup
	// Notes are follow-ups for the summary (skips, warnings).
	Notes []string
}

// Engine installs plans into the user's aqua global config.
type Engine struct {
	Manifest manifest.Manifest
	Aqua     Aqua
	Run      sys.Runner
	Env      sys.Env
	// Output receives aqua's output.
	Output   io.Writer
	Reporter Reporter
	Options  Options
	// Observed is core's view of PATH, the merge's probe.
	Observed Observations
}

type stepFunc func(ctx context.Context, plan Plan, st *runState) Outcome

type runState struct {
	token  string
	paths  globalcfg.Paths
	result Result
}

// Install runs every step for plan, stopping at the first failure.
func (e *Engine) Install(ctx context.Context, plan Plan) (Result, error) {
	if len(plan.Packages) == 0 {
		return Result{}, ErrEmptySelection
	}
	if e.Options.StateDir == "" {
		return Result{}, fmt.Errorf("the golem state dir is unknown")
	}
	unlock, err := lockFile(LockFile(e.Options.StateDir))
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	st, err := e.newRunState(ctx, plan)
	if err != nil {
		return Result{}, err
	}
	steps := map[Step]stepFunc{
		StepAqua:     e.prepareAqua,
		StepConfig:   e.mergeConfig,
		StepPackages: e.installPackages,
	}
	for _, step := range Steps {
		e.Reporter.Start(step)
		out := steps[step](ctx, plan, st)
		e.Reporter.Finish(step, out)
		if out.Err != nil {
			return st.result, fmt.Errorf("%s: %w", strings.ToLower(step.String()), out.Err)
		}
	}
	globalConflict, policyConflict := SettingsConflicts(e.Env.Getenv, e.Options.Home, st.paths)
	st.result.Shell = PlanShellSetup(ShellInput{
		Home: e.Options.Home, Shell: e.Options.Shell, PathEnv: e.Env.Getenv("PATH"),
		BinDir: st.result.Aqua.BinDir(), Paths: st.paths,
		GlobalConflict: globalConflict, PolicyConflict: policyConflict,
	})
	return st.result, nil
}

func (e *Engine) newRunState(ctx context.Context, plan Plan) (*runState, error) {
	paths, err := globalcfg.ResolvePaths(e.Env.Getenv, e.Options.Home)
	if err != nil {
		return nil, err
	}
	st := &runState{paths: paths}
	st.result.Config.Paths = paths
	st.result.Notes = settingsNotes(e.Env.Getenv, e.Options.Home, e.Options.Shell, paths)
	st.token = DerivedToken(ctx, e.Run, e.Env)
	if missing := plan.Private(); len(missing) > 0 && !HasToken(e.Env, st.token) {
		st.result.Notes = append(st.result.Notes, privateTokenNote(missing))
	}
	if !e.Observed.Available {
		st.result.Notes = append(st.result.Notes,
			"golem core's tool report is unavailable, so tool versions on PATH are unknown: tools already on PATH were left alone and no pin was raised")
	}
	return st, nil
}

func privateTokenNote(pkgs []manifest.Package) string {
	names := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		names = append(names, p.Binary)
	}
	return fmt.Sprintf("%s download from a private repository and need a GitHub token: run `gh auth login`, or set AQUA_GITHUB_TOKEN",
		strings.Join(names, ", "))
}

func (e *Engine) prepareAqua(ctx context.Context, _ Plan, st *runState) Outcome {
	a := e.Aqua
	a.WorkDir = e.Options.StateDir
	tool, err := a.Ensure(ctx, st.token)
	st.result.Aqua = tool
	if err != nil {
		return Outcome{Err: err}
	}
	if tool.Bootstrapped {
		return Outcome{Note: "installed aqua " + tool.Version + " into " + tool.Root}
	}
	return Outcome{Note: "using aqua " + tool.Version + " at " + tool.Binary}
}

// mergeConfig merges the plan into the global config, policy and Golem
// registry file. Nothing is lowered and nothing satisfied is added.
func (e *Engine) mergeConfig(_ context.Context, plan Plan, st *runState) Outcome {
	tools, probes := e.mergeInputs(plan)
	std := globalcfg.StandardRegistry{Ref: e.Manifest.StandardRef()}
	report, err := globalcfg.Apply(st.paths, tools, probes, std, globalcfg.Options{})
	st.result.Config = report
	if err != nil {
		return Outcome{Err: err}
	}
	return Outcome{Note: describeMerge(report)}
}

// mergeInputs turns the plan into merge tools, with core's minimums, and
// core's PATH observations into probes. Without core's report a tool on PATH
// is reported at an unknown version, which never counts as below a minimum.
func (e *Engine) mergeInputs(plan Plan) ([]globalcfg.Tool, map[string]globalcfg.Probe) {
	tools := make([]globalcfg.Tool, 0, len(plan.Packages))
	probes := make(map[string]globalcfg.Probe, len(plan.Packages))
	for _, p := range plan.Packages {
		obs, known := e.Observed.Tools[p.Binary]
		tools = append(tools, globalcfg.Tool{Name: p.Name, Version: p.Version, Registry: p.Registry, Min: obs.Min, Installable: p.Installable})
		probes[p.Name] = e.probe(p.Binary, obs, known && e.Observed.Available)
	}
	return tools, probes
}

func (e *Engine) probe(binary string, obs Observation, known bool) globalcfg.Probe {
	if known {
		if obs.Found == "" {
			return globalcfg.Probe{}
		}
		return globalcfg.Probe{Versions: []string{obs.Found}}
	}
	if _, err := e.Env.LookPath(binary); err == nil {
		return globalcfg.Probe{Versions: []string{unknownVersion}}
	}
	return globalcfg.Probe{}
}

func describeMerge(r globalcfg.Report) string {
	counts := map[globalcfg.Action]int{}
	for _, c := range r.Packages {
		counts[c.Action]++
	}
	return fmt.Sprintf("%d added, %d bumped, %d untouched in %s",
		counts[globalcfg.Added], counts[globalcfg.Bumped], counts[globalcfg.Untouched]+counts[globalcfg.Skipped], r.Paths.GlobalConfig)
}

// installPackages runs `aqua -c <global config> install` with the root, the
// global config and the policy exported, so aqua honours the policy Golem
// just merged even before the user's shell exports it.
func (e *Engine) installPackages(ctx context.Context, _ Plan, st *runState) Outcome {
	err := e.Run.Run(ctx, sys.Command{
		Name:   st.result.Aqua.Binary,
		Args:   InstallArgs(st.paths.GlobalConfig),
		Env:    e.aquaEnv(st),
		Stdout: e.Output,
		Stderr: e.Output,
	})
	if err != nil {
		return Outcome{Err: fmt.Errorf("aqua install: %w", err)}
	}
	st.result.Installed = true
	return Outcome{Note: "every package in " + st.paths.GlobalConfig}
}

// aquaEnv is the environment every aqua command of the run gets: the root,
// the global config and the policy the install resolved.
func (e *Engine) aquaEnv(st *runState) []string {
	return AquaEnv(e.Env.Environ(), st.result.Aqua.Root,
		envList(e.Env.Getenv, envAquaGlobalConfig, st.paths.GlobalConfig, st.paths.GlobalFromEnv),
		envList(e.Env.Getenv, envAquaPolicyConfig, st.paths.Policy, st.paths.PolicyFromEnv),
		st.token)
}

// envList keeps the user's list when the file came from it, and otherwise
// names only the file Golem resolved.
func envList(getenv func(string) string, name, file string, fromEnv bool) string {
	if fromEnv {
		return getenv(name)
	}
	return filepath.Clean(file)
}
