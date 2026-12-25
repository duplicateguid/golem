package builder

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/charmbracelet/log"

	"udit.ca/golem/internal/layout"
	"udit.ca/golem/internal/scanpaths"
)

const (
	// DefaultPnpmBuildImage is the default Docker image for pnpm/Node builds.
	// It resolves to a shell-capable pnpm image whose bundled pnpm is used
	// as-is (Corepack is never enabled and no packageManager pin is injected).
	DefaultPnpmBuildImage = ImageRegistryPrefix + "build-pnpm" + defaultImageTag

	// DefaultPnpmStoreDir is the default pnpm content-addressable store path.
	// It is relative so it resolves under the writable working directory in
	// both the container (/app/.pnpm-store) and local (<projectDir>/.pnpm-store)
	// execution paths, avoiding writes to an unwritable HOME.
	DefaultPnpmStoreDir = scanpaths.PnpmStoreDir

	// DefaultPnpmLintScript is the default package.json script for linting.
	DefaultPnpmLintScript = "lint"
	// DefaultPnpmBuildScript is the default package.json script for building.
	DefaultPnpmBuildScript = "build"
	// DefaultPnpmTestScript is the default package.json script for tests.
	DefaultPnpmTestScript = "test:coverage"
)

// PnpmBuildOptions configures a pnpm/Node frontend project build.
type PnpmBuildOptions struct {
	// ProjectDir is the path to the project directory (contains package.json).
	ProjectDir string
	// ProjectName is the project name for artifact output. Defaults to the
	// base name of the resolved project directory if empty.
	ProjectName string
	// ArtifactDir is the output directory for build artifacts.
	// Defaults to artifacts/projects/<ProjectName> if empty.
	ArtifactDir string
	// BuildImage is the Docker image for builds.
	// Defaults to DefaultPnpmBuildImage if empty.
	BuildImage string
	// Local runs the build with the host toolchain via mise instead of Docker.
	Local bool
	// SkipValidation skips both the lint and test steps.
	SkipValidation bool
	// SkipLint skips only the lint step. Ignored when SkipValidation is set.
	SkipLint bool
	// LintScript is the package.json script name for linting.
	// Defaults to DefaultPnpmLintScript if empty. A missing lint script is
	// auto-skipped rather than treated as an error.
	LintScript string
	// BuildScript is the package.json script name for the build.
	// Defaults to DefaultPnpmBuildScript if empty. A missing build script is
	// a hard error.
	BuildScript string
	// TestScript is the package.json script name for tests.
	// Defaults to DefaultPnpmTestScript if empty. A missing test script is a
	// hard error unless validation is skipped.
	TestScript string
	// StoreDir is the pnpm store directory passed to `pnpm install`.
	// Defaults to DefaultPnpmStoreDir if empty.
	StoreDir string
	// Semver is the semantic version string for the build (informational).
	Semver string
	// PullPolicy controls the Docker pull behaviour ("always", "missing", or
	// "never"). Defaults to DefaultPullPolicy if empty. Ignored when Local.
	PullPolicy string
	// FrozenLockfile requests `pnpm install --frozen-lockfile`, which requires
	// an in-sync pnpm-lock.yaml. Callers (the CLI) default this to true; when
	// true a pnpm-lock.yaml is required up front.
	FrozenLockfile bool
	// ExtraArgs are caller-supplied arguments forwarded to the BUILD script
	// only: they are appended to that step as
	// `pnpm run <BuildScript> -- <args...>`, the pnpm-idiomatic way to pass
	// arguments through to the underlying script. They are deliberately NOT
	// applied to the install, lint, or test steps.
	//
	// The pnpm builder interpolates its steps into a single &&-joined string
	// executed via `sh -c` (container) or `<shell> -c` (--local), so every
	// entry is shell-quoted with shellQuoteArg before interpolation. Values
	// containing spaces, quotes, newlines, or shell metacharacters such as
	// ';', '&&', '|', '`' or '$(...)' therefore reach the script as inert
	// literal arguments and cannot inject additional commands.
	ExtraArgs []string
	// ExtraEnv are caller-supplied environment variables, each either
	// "KEY=VALUE" or a bare "KEY" meaning "inherit KEY from the host".
	//
	// On the container path they are rendered as Docker `-e` flags appended
	// AFTER golem's own -e flags (pnpmCacheEnvArgs), so a caller who
	// deliberately overrides HOME, XDG_CACHE_HOME, or CI wins — Docker's last
	// -e for a given key takes effect. On the --local path they are appended
	// to the command environment after CI=true, with a bare "KEY" resolved
	// from the host environment and skipped when it is unset, mirroring
	// Docker's inherit-from-host semantics.
	ExtraEnv []string
}

// packageJSON captures the subset of package.json this builder inspects.
type packageJSON struct {
	Scripts        map[string]string `json:"scripts"`
	PackageManager string            `json:"packageManager"`
	Engines        struct {
		Pnpm string `json:"pnpm"`
	} `json:"engines"`
}

// resolvePnpmDefaults fills in default values for unset optional fields.
func (o *PnpmBuildOptions) resolvePnpmDefaults() {
	if o.ProjectName == "" && o.ProjectDir != "" {
		if abs, err := filepath.Abs(o.ProjectDir); err == nil {
			o.ProjectName = filepath.Base(abs)
		} else {
			o.ProjectName = filepath.Base(o.ProjectDir)
		}
	}
	if o.ArtifactDir == "" && o.ProjectName != "" {
		o.ArtifactDir = filepath.Join("artifacts", "projects", o.ProjectName)
	}
	if o.BuildImage == "" {
		o.BuildImage = ResolveDefaultImage(DefaultPnpmBuildImage)
	} else {
		o.BuildImage = qualifyBuildImage(o.BuildImage)
	}
	if o.PullPolicy == "" {
		o.PullPolicy = DefaultPullPolicy
	}
	o.PullPolicy = EffectivePullPolicy(o.BuildImage, o.PullPolicy)
	if o.StoreDir == "" {
		o.StoreDir = DefaultPnpmStoreDir
	}
	if o.LintScript == "" {
		o.LintScript = DefaultPnpmLintScript
	}
	if o.BuildScript == "" {
		o.BuildScript = DefaultPnpmBuildScript
	}
	if o.TestScript == "" {
		o.TestScript = DefaultPnpmTestScript
	}
}

// BuildPnpmProject builds and validates a pnpm/Node frontend project. The
// bundled pnpm from the build image (or the host toolchain under --local) is
// used as-is: Corepack is never enabled and no packageManager pin is injected.
// The fixed step order is install -> lint -> build -> test, executed as a
// single `&&`-joined shell sequence.
func BuildPnpmProject(opts PnpmBuildOptions) error {
	if strings.TrimSpace(opts.ProjectDir) == "" {
		return fmt.Errorf("pnpm build: project directory is required")
	}

	opts.resolvePnpmDefaults()

	if err := validatePnpmProjectName(opts.ProjectName); err != nil {
		return err
	}
	if err := ValidateEnvVars(opts.ExtraEnv); err != nil {
		return fmt.Errorf("pnpm build: %w", err)
	}
	if !opts.Local {
		if err := ValidatePullPolicy(opts.PullPolicy); err != nil {
			return err
		}
	}

	absDir, err := filepath.Abs(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("resolving project directory: %w", err)
	}

	if err := validatePnpmProject(absDir, opts.ProjectDir, opts.FrozenLockfile); err != nil {
		return err
	}

	pkg, err := loadPackageJSON(absDir)
	if err != nil {
		return err
	}
	warnPnpmPackageManager(pkg)

	steps, err := detectPnpmScripts(pkg, &opts)
	if err != nil {
		return err
	}

	sequence := pnpmScriptSequence(&opts, steps)
	log.Infof("Building %s (pnpm) with steps: %s", opts.ProjectName, strings.Join(steps, ", "))

	if err := runPnpmSequence(&opts, absDir, sequence, steps); err != nil {
		return err
	}

	// Copy any produced artifacts first: copyBuildArtifacts cleans the
	// destination, so coverage must be staged into it afterwards.
	if err := copyBuildArtifacts(filepath.Join(absDir, "artifacts"), opts.ArtifactDir); err != nil {
		return err
	}

	// Only stage coverage when the test step actually ran. With
	// --skip-validation the test step is skipped, so staging would publish a
	// stale coverage/lcov.info left over from an earlier run and mislead
	// CI/Sonar.
	if opts.SkipValidation {
		return nil
	}
	return stagePnpmCoverage(absDir, opts.ArtifactDir)
}

// validatePnpmProject verifies the project directory contains package.json and,
// when a frozen lockfile is requested, a pnpm-lock.yaml. displayDir is the raw
// (possibly relative) path used in messages.
func validatePnpmProject(absDir, displayDir string, frozen bool) error {
	if !fileExists(filepath.Join(absDir, "package.json")) {
		return fmt.Errorf("no package.json found in %s.\n"+
			"A pnpm project must contain a package.json at its root", displayDir)
	}
	if frozen && !fileExists(filepath.Join(absDir, "pnpm-lock.yaml")) {
		return fmt.Errorf("no pnpm-lock.yaml found in %s.\n"+
			"A frozen install (--frozen-lockfile) requires a committed lockfile.\n"+
			"Run `pnpm install` in the project and commit the generated "+
			"pnpm-lock.yaml, or disable the frozen lockfile", displayDir)
	}
	return nil
}

// validatePnpmProjectName rejects names outside the safe path charset and
// requires at least one alphanumeric character so reserved path names like "."
// and ".." (which would let a derived ArtifactDir escape the per-project
// directory) are blocked. It mirrors the Python builder's name validation.
func validatePnpmProjectName(name string) error {
	if pythonProjectNamePattern.MatchString(name) && pythonProjectNameAlnum.MatchString(name) {
		return nil
	}
	return fmt.Errorf("pnpm build: invalid project name %q: must contain only "+
		"letters, digits, '.', '_', or '-' and include at least one letter or "+
		"digit. Rename the project directory or pass a valid --project-name", name)
}

// loadPackageJSON reads and parses the project's package.json.
func loadPackageJSON(absDir string) (*packageJSON, error) {
	data, err := os.ReadFile(filepath.Join(absDir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("reading package.json: %w", err)
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("parsing package.json: %w", err)
	}
	return &pkg, nil
}

// warnPnpmPackageManager emits targeted hints about Corepack pitfalls without
// modifying the project. A stale `packageManager` pin makes an always-latest
// pnpm image crash every call ("Cannot use 'in' operator to search for
// 'integrity' in undefined"), so it is called out explicitly. engines.pnpm is
// treated only as an advisory floor.
func warnPnpmPackageManager(pkg *packageJSON) {
	if strings.TrimSpace(pkg.PackageManager) != "" {
		log.Warnf("package.json pins packageManager=%q; remove `packageManager` "+
			"from package.json and use `engines.pnpm` instead. A stale pin makes "+
			"the build image's pnpm crash on every call.", pkg.PackageManager)
	}
	if eng := strings.TrimSpace(pkg.Engines.Pnpm); eng != "" {
		log.Infof("package.json declares engines.pnpm=%q (advisory floor only; "+
			"the build image's pnpm is used as-is).", eng)
	}
}

// detectPnpmScripts resolves the ordered list of `pnpm run <script>` steps to
// run (lint, build, test) based on the scripts present in package.json and the
// skip options. A missing lint script is auto-skipped; a missing build or
// (unskipped) test script is a hard error.
func detectPnpmScripts(pkg *packageJSON, opts *PnpmBuildOptions) ([]string, error) {
	var steps []string

	lintWanted := !opts.SkipValidation && !opts.SkipLint
	if lintWanted {
		if hasScript(pkg, opts.LintScript) {
			steps = append(steps, opts.LintScript)
		} else {
			log.Infof("No %q script in package.json; skipping lint.", opts.LintScript)
		}
	}

	if !hasScript(pkg, opts.BuildScript) {
		return nil, fmt.Errorf("pnpm build: no %q script in package.json.\n"+
			"Add a build script or pass --build-script with the correct name", opts.BuildScript)
	}
	steps = append(steps, opts.BuildScript)

	if !opts.SkipValidation {
		if !hasScript(pkg, opts.TestScript) {
			return nil, fmt.Errorf("pnpm build: no %q script in package.json.\n"+
				"Add a test script, pass --test-script with the correct name, or "+
				"use --skip-validation", opts.TestScript)
		}
		steps = append(steps, opts.TestScript)
	}

	return steps, nil
}

// hasScript reports whether package.json defines a non-empty script named name.
// A script whose value is empty or whitespace-only is treated as absent so a
// missing lint is auto-skipped (rather than running an empty command) and a
// missing build/test surfaces the actionable "no <script> script" error up
// front instead of an opaque pnpm failure later.
func hasScript(pkg *packageJSON, name string) bool {
	if pkg == nil || pkg.Scripts == nil {
		return false
	}
	return strings.TrimSpace(pkg.Scripts[name]) != ""
}

// pnpmScriptSequence assembles the `&&`-joined shell command: a `pnpm install`
// (optionally frozen) followed by each enabled `pnpm run <script>` step. When
// opts.ExtraArgs is non-empty they are appended to the build step alone as
// `pnpm run <build> -- <args...>`, shell-quoted so they are inert literals.
// With no ExtraArgs the produced sequence is byte-identical to the sequence
// produced before pass-through support existed.
func pnpmScriptSequence(opts *PnpmBuildOptions, steps []string) string {
	install := []string{"pnpm", "install"}
	if opts.FrozenLockfile {
		install = append(install, "--frozen-lockfile")
	}
	install = append(install, "--store-dir", shellQuoteArg(opts.StoreDir))

	buildIdx := pnpmBuildStepIndex(opts, steps)
	cmds := []string{strings.Join(install, " ")}
	for i, s := range steps {
		step := "pnpm run " + shellQuoteArg(s)
		if i == buildIdx && len(opts.ExtraArgs) > 0 {
			step += " -- " + shellQuoteArgs(opts.ExtraArgs)
		}
		cmds = append(cmds, step)
	}
	return strings.Join(cmds, " && ")
}

// pnpmBuildStepIndex returns the index of the build step within the fixed
// lint -> build -> test ordering produced by detectPnpmScripts, or -1 when no
// step matches opts.BuildScript. A trailing test step is skipped before the
// search so that a configuration where the lint and build script names are
// identical still resolves to the build step (the later of the two matches).
func pnpmBuildStepIndex(opts *PnpmBuildOptions, steps []string) int {
	last := len(steps) - 1
	if last >= 0 && steps[last] == opts.TestScript && opts.TestScript != opts.BuildScript {
		last--
	}
	for i := last; i >= 0; i-- {
		if steps[i] == opts.BuildScript {
			return i
		}
	}
	return -1
}

// shellSafeArgPattern matches values made up solely of characters that are
// inert and identical across POSIX sh and cmd.exe, so they need no quoting.
var shellSafeArgPattern = regexp.MustCompile(`^[A-Za-z0-9._:/@=+-]+$`)

// shellQuoteArg returns arg unchanged when it is non-empty and contains only
// shell-safe characters; otherwise it wraps arg in POSIX single quotes so a
// --store-dir, script name, or caller-supplied pass-through argument
// containing whitespace or shell metacharacters cannot break or inject into
// the `sh -c` sequence. Ordinary values (e.g. ".pnpm-store", "test:coverage",
// "--mode") stay unquoted and so also work under the Windows cmd.exe
// fallback; exotic values are neutralized under the POSIX sh path (the
// container path and the default --local shell).
func shellQuoteArg(arg string) string {
	if arg != "" && shellSafeArgPattern.MatchString(arg) {
		return arg
	}
	return posixSingleQuote(arg)
}

// posixSingleQuote wraps arg in POSIX single quotes, which suppress every
// form of shell expansion, and neutralizes any embedded single quote by
// closing the quoted run, emitting a backslash-escaped quote, and reopening
// it. The result is always a single shell word, whatever arg contains —
// including spaces, newlines, backticks, "$(...)", ";", "&&", "|", and
// quotes.
func posixSingleQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// shellQuoteArgs shell-quotes every element of args with shellQuoteArg and
// joins the results with a single space, ready to be interpolated into the
// &&-joined shell sequence. It returns "" for an empty or nil slice.
func shellQuoteArgs(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, shellQuoteArg(arg))
	}
	return strings.Join(quoted, " ")
}

// runPnpmSequence dispatches to the container or local execution path and wraps
// failures with an actionable lockfile-mismatch hint (kept distinct from the
// Corepack/packageManager warning).
func runPnpmSequence(opts *PnpmBuildOptions, absDir, sequence string, steps []string) error {
	var err error
	if opts.Local {
		err = runPnpmLocal(opts, absDir, sequence, steps)
	} else {
		err = runPnpmContainer(opts, absDir, sequence)
	}
	if err != nil {
		return fmt.Errorf("pnpm build failed: %w.\n"+
			"If this is a lockfileVersion mismatch, regenerate pnpm-lock.yaml "+
			"with the pnpm major version bundled in the build image "+
			"(run `pnpm install` and commit the updated lockfile)", err)
	}
	return nil
}

// pnpmCacheEnvArgs returns Docker `-e` flags that point HOME and the XDG cache
// at writable locations under /tmp. The image runs as the host user (see
// DockerUserFlag), whose UID typically has no writable home inside the
// container; the pnpm store itself lives under the writable workdir via
// --store-dir.
//
// CI=true makes pnpm run non-interactively: when an existing node_modules was
// linked against a different store (common when a project was built locally
// first), pnpm otherwise tries to prompt before purging it and aborts in the
// non-TTY container with ERR_PNPM_ABORTED_REMOVE_MODULES_DIR_NO_TTY.
func pnpmCacheEnvArgs() []string {
	return []string{
		"-e", "HOME=/tmp",
		"-e", "XDG_CACHE_HOME=/tmp",
		"-e", "CI=true",
	}
}

// runPnpmContainer runs the pnpm sequence inside the build image, bind-mounting
// the project at /app and running the sequence via `sh -c`.
func runPnpmContainer(opts *PnpmBuildOptions, absDir, sequence string) error {
	args := []string{"run", "--rm", "--pull", opts.PullPolicy}
	args = append(args, DockerUserFlag()...)
	args = append(args, SupplementaryGroupArgs()...)
	args = append(args, pnpmCacheEnvArgs()...)
	// Caller -e flags come last so an explicit override of HOME,
	// XDG_CACHE_HOME, or CI wins: Docker honours the last -e for a key.
	args = append(args, DockerEnvArgs(opts.ExtraEnv)...)
	args = append(args,
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/app", filepath.ToSlash(absDir)),
		"-w", "/app",
		"--entrypoint", "sh",
		opts.BuildImage,
		"-c", sequence,
	)
	return runDockerWithLabel(fmt.Sprintf("pnpm build %s", opts.ProjectName), args...)
}

// runPnpmLocal runs the pnpm sequence on the host via mise, executing in the
// project directory (no Docker). CI=true is exported so pnpm stays
// non-interactive (it never prompts before purging a stale node_modules),
// matching the container path. opts.ExtraEnv is applied after CI=true so a
// caller overriding it wins, matching the container path's -e ordering.
func runPnpmLocal(opts *PnpmBuildOptions, absDir, sequence string, steps []string) error {
	mise, err := resolveMiseBinary()
	if err != nil {
		return err
	}
	shell, flag := localShellCommand()
	if shell == "cmd" {
		if err := assertCmdSafeArgs(opts.StoreDir, steps, opts.ExtraArgs); err != nil {
			return err
		}
	}
	cmd := exec.Command(mise, "exec", "--", shell, flag, sequence)
	cmd.Dir = absDir
	cmd.Env = append(os.Environ(), "CI=true")
	cmd.Env = append(cmd.Env, resolveLocalEnv(opts.ExtraEnv)...)
	return Runner.RunCmd(fmt.Sprintf("pnpm build %s (local)", opts.ProjectName), cmd)
}

// assertCmdSafeArgs rejects interpolated values that are not inert under
// cmd.exe. The &&-joined sequence is built with POSIX single-quoting
// (shellQuoteArg), which cmd.exe does not honour, so on the Windows `cmd /c`
// fallback a --store-dir, script name, or caller pass-through argument
// containing spaces or shell metacharacters could be split or reinterpreted.
// Since these values are CLI-controlled, we fail fast with an actionable
// message rather than run an unsafely quoted command; the container path and
// the POSIX `sh` --local path are unaffected.
func assertCmdSafeArgs(storeDir string, steps, extraArgs []string) error {
	unsafe := func(kind, v string) error {
		return fmt.Errorf("pnpm build: %s %q contains characters unsafe for the "+
			"Windows cmd.exe fallback shell; install a POSIX sh (e.g. Git Bash) on "+
			"PATH, or use only characters matching %s", kind, v, shellSafeArgPattern.String())
	}
	if !shellSafeArgPattern.MatchString(storeDir) {
		return unsafe("--store-dir", storeDir)
	}
	for _, s := range steps {
		if !shellSafeArgPattern.MatchString(s) {
			return unsafe("script", s)
		}
	}
	for _, a := range extraArgs {
		if !shellSafeArgPattern.MatchString(a) {
			return unsafe("pass-through argument", a)
		}
	}
	return nil
}

// shellLookPath and runtimeGOOS are overridable in tests.
var shellLookPath = exec.LookPath
var runtimeGOOS = runtime.GOOS

// localShellCommand picks the shell used to run the &&-joined pnpm sequence on
// the host. It prefers a POSIX `sh` (present on Linux/macOS and via Git Bash or
// mise on Windows) and falls back to `cmd /c` on Windows when no `sh` is on
// PATH, so --local works on a bare Windows host. The `&&` separator and the
// simple `pnpm ...` invocations are valid in both shells.
func localShellCommand() (shell, flag string) {
	if _, err := shellLookPath("sh"); err == nil {
		return "sh", "-c"
	}
	if runtimeGOOS == "windows" {
		return "cmd", "/c"
	}
	return "sh", "-c"
}

// miseLookPath and miseUserBinPath are overridable in tests.
var miseLookPath = exec.LookPath
var miseUserBinPath = func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "bin", "mise")
}

// resolveMiseBinary locates the mise binary on PATH or at $HOME/.local/bin/mise,
// returning an actionable error when it is absent.
func resolveMiseBinary() (string, error) {
	if path, err := miseLookPath("mise"); err == nil {
		return path, nil
	}
	if fallback := miseUserBinPath(); fallback != "" && fileExists(fallback) {
		return fallback, nil
	}
	return "", fmt.Errorf("mise not found: --local requires mise on PATH or at " +
		"$HOME/.local/bin/mise.\nInstall it from https://mise.jdx.dev, or drop " +
		"--local to build in the container")
}

// stagePnpmCoverage copies <projectDir>/coverage/lcov.info to
// <artifactDir>/test-results/lcov.info, rewriting each `SF:` path so it is
// repo-root relative (SF:<projects>/<dir>/...) only when the project lives
// directly under the projects directory. The rewrite prefix is derived from
// the on-disk directory base name (not a caller-supplied project name) so a
// `--project-name` override cannot point coverage at a path that does not
// exist in the repo. Absent coverage is tolerated.
func stagePnpmCoverage(absDir, artifactDir string) error {
	srcPath := filepath.Join(absDir, "coverage", "lcov.info")
	data, err := os.ReadFile(srcPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("reading coverage report: %w", err)
	}

	content := string(data)
	projects := layout.For(".").Projects
	if strings.HasSuffix(filepath.ToSlash(filepath.Dir(absDir)), "/"+projects) {
		content = rewriteLcovSourcePaths(content, projects+"/"+filepath.Base(absDir))
	}

	destDir := filepath.Join(artifactDir, "test-results")
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("creating coverage output directory: %w", err)
	}
	destPath := filepath.Join(destDir, "lcov.info")
	if err := os.WriteFile(destPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("writing coverage report: %w", err)
	}
	log.Infof("Coverage staged to %s", destPath)
	return nil
}

// rewriteLcovSourcePaths prefixes each relative `SF:` source path with
// projectPath/ so coverage resolves from the repository root. Absolute
// paths (POSIX, Windows drive-letter, or UNC), paths that already carry the
// prefix, and paths containing a `..` segment are left unchanged, guarding
// against escaping the project directory and misattributing coverage to files
// outside it.
func rewriteLcovSourcePaths(content, projectPath string) string {
	prefix := projectPath + "/"
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "SF:") {
			continue
		}
		path := strings.TrimPrefix(line[len("SF:"):], "./")
		if path == "" || isAbsoluteLcovPath(path) || strings.HasPrefix(path, prefix) || hasParentSegment(path) {
			continue
		}
		lines[i] = "SF:" + prefix + path
	}
	return strings.Join(lines, "\n")
}

// windowsAbsPathPattern matches Windows drive-letter absolute paths such as
// `C:\repo\src` or `C:/repo/src`.
var windowsAbsPathPattern = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// isAbsoluteLcovPath reports whether an LCOV `SF:` path is absolute in an
// OS-independent way. LCOV files produced on Windows local builds may carry
// drive-letter (`C:\...`) or UNC (`\\server\...`) paths, none of which start
// with `/`, so a POSIX-only check would incorrectly rewrite them.
func isAbsoluteLcovPath(path string) bool {
	return strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, `\\`) ||
		strings.HasPrefix(path, "//") ||
		windowsAbsPathPattern.MatchString(path)
}

// hasParentSegment reports whether a path contains a `..` segment (so it could
// traverse out of the project directory once prefixed). It splits on both `/`
// and `\` so Windows-style relative paths are covered too.
func hasParentSegment(path string) bool {
	for _, seg := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}
