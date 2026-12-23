//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// These tests guard the WIRING rather than the guard script. The script itself
// is correct in isolation and was correct in isolation when it turned five CI
// plugin jobs red: the defect was that the wrong mode was attached to the wrong
// tasks, and that no environment other than a developer machine had ever been
// given a compiler to designate.
//
// Nothing here executes a build. Each test reads a declaration and fails when
// the declaration stops expressing the property, so removing a dep line, adding
// a bootstrap-using task without an assertion, or dropping the CI designation
// is a red test rather than a red CI run three merges later.

const (
	designatedAssertTask = "assert-bootstrap-designated"
	releasedAssertTask   = "assert-bootstrap-released"

	// bootstrapRef is how a task names the compiler it will run.
	bootstrapRef = "{{.GOLEM_BOOTSTRAP}}"
)

// bootstrapWriters are the tasks that legitimately reference the compiler path
// without asserting it first, because they are what put it there or what checks
// it. Everything else that names the path is about to execute it.
var bootstrapWriters = map[string]bool{
	"bootstrap":          true,
	designatedAssertTask: true,
	releasedAssertTask:   true,
}

type taskfileDoc struct {
	Tasks map[string]taskEntry `yaml:"tasks"`
}

type taskEntry struct {
	Deps      []yaml.Node `yaml:"deps"`
	Cmds      []yaml.Node `yaml:"cmds"`
	Generates []string    `yaml:"generates"`
}

// depNames flattens a task's deps, which go-task allows to be either a bare
// task name or a mapping with a "task" key.
func depNames(t *testing.T, entry taskEntry) []string {
	t.Helper()

	names := make([]string, 0, len(entry.Deps))
	for _, node := range entry.Deps {
		var name string
		if err := node.Decode(&name); err == nil {
			names = append(names, name)
			continue
		}

		var mapping struct {
			Task string `yaml:"task"`
		}
		if err := node.Decode(&mapping); err != nil {
			t.Fatalf("cannot decode dep at line %d: %v", node.Line, err)
		}
		names = append(names, mapping.Task)
	}
	return names
}

// stripComments clears comments from a node tree in place. cmdText renders
// nodes back to YAML to search them, and yaml.v3 round-trips comments, so
// without this a scan matches the prose EXPLAINING a flag as readily as the
// flag itself — a test that passes because someone described the property.
func stripComments(node *yaml.Node) {
	if node == nil {
		return
	}
	node.HeadComment = ""
	node.LineComment = ""
	node.FootComment = ""
	for _, child := range node.Content {
		stripComments(child)
	}
}

// cmdText renders a task's commands back to YAML so they can be searched for a
// reference to the compiler, whatever shape the individual command took.
// Comments are removed first: only what the shell will actually run counts.
func cmdText(t *testing.T, entry taskEntry) string {
	t.Helper()

	if len(entry.Cmds) == 0 {
		return ""
	}

	cmds := make([]yaml.Node, len(entry.Cmds))
	copy(cmds, entry.Cmds)
	for i := range cmds {
		stripComments(&cmds[i])
	}

	rendered, err := yaml.Marshal(cmds)
	if err != nil {
		t.Fatalf("cannot render cmds: %v", err)
	}
	return string(rendered)
}

func loadRootTaskfile(t *testing.T) taskfileDoc {
	t.Helper()

	path := filepath.Join(repoRootForGuards(t), "taskfile.yml")
	raw, err := os.ReadFile(path) //nolint:gosec // path is the repository root taskfile
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}

	var doc taskfileDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("cannot parse %s: %v", path, err)
	}
	if len(doc.Tasks) == 0 {
		t.Fatalf("%s declares no tasks; the parse is wrong, not the taskfile", path)
	}
	return doc
}

func containsName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// TestEveryBootstrapUsingTaskAssertsItsCompiler is the test that generalises
// the CI break. A new build task that runs the compiler without asserting it
// would inherit whatever the path happens to hold — silently on a machine where
// it is populated, and as a confusing "file not found" everywhere else. This
// fails the moment such a task is added, rather than when someone runs it.
func TestEveryBootstrapUsingTaskAssertsItsCompiler(t *testing.T) {
	doc := loadRootTaskfile(t)

	checked := 0
	for name, entry := range doc.Tasks {
		if bootstrapWriters[name] || !strings.Contains(cmdText(t, entry), bootstrapRef) {
			continue
		}
		checked++

		deps := depNames(t, entry)
		if containsName(deps, designatedAssertTask) || containsName(deps, releasedAssertTask) {
			continue
		}
		t.Errorf("task %q runs %s but depends on neither %s nor %s; "+
			"a task that executes the compiler must first assert which compiler it is (deps: %v)",
			name, bootstrapRef, designatedAssertTask, releasedAssertTask, deps)
	}

	if checked == 0 {
		t.Fatalf("no task was found running %s; the search is wrong, not the taskfile", bootstrapRef)
	}
}

// TestSelfHostingBuildAssertsAReleasedCompiler covers property B. build-cli is
// golem compiling golem, so instrument and specimen are the same code and a
// defect in the build path could be present in both without either revealing
// it. Only a released compiler breaks that circularity.
func TestSelfHostingBuildAssertsAReleasedCompiler(t *testing.T) {
	doc := loadRootTaskfile(t)

	entry, ok := doc.Tasks["build-cli"]
	if !ok {
		t.Fatal("build-cli is absent from the root taskfile")
	}

	deps := depNames(t, entry)
	if !containsName(deps, releasedAssertTask) {
		t.Errorf("build-cli must depend on %s: it is self-hosting, so the compiler "+
			"must be a release and not merely designated (deps: %v)", releasedAssertTask, deps)
	}
}

// TestPluginBuildsAssertDesignationNotRelease covers the inverse, and is the
// test that would have caught the red CI directly. These tasks compile a
// plugin, not the CLI, so there is no circularity for a release to break — and
// CI hands them the golem built from the commit under test on purpose, per ADR
// "Golem Builds Itself". Demanding a release there rejects the correct
// compiler, which is what happened.
func TestPluginBuildsAssertDesignationNotRelease(t *testing.T) {
	doc := loadRootTaskfile(t)

	checked := 0
	for name, entry := range doc.Tasks {
		if !strings.HasPrefix(name, "build-golem-") {
			continue
		}
		checked++

		deps := depNames(t, entry)
		if !containsName(deps, designatedAssertTask) {
			t.Errorf("plugin task %q must depend on %s (deps: %v)", name, designatedAssertTask, deps)
		}
		if containsName(deps, releasedAssertTask) {
			t.Errorf("plugin task %q depends on %s, but it is not self-hosting: it compiles a "+
				"plugin with the golem under test. Requiring a release here rejects the "+
				"compiler CI deliberately provides. Use %s.",
				name, releasedAssertTask, designatedAssertTask)
		}
	}

	if checked == 0 {
		t.Fatal("no build-golem-* task was found; the search is wrong, not the taskfile")
	}
}

// TestSetupGolemPinIsImmutable is what makes property A enforced in CI rather
// than exempted there. The taskfile has no PATH fallback by design, so a CI job
// that merely puts golem on PATH has no compiler as far as the build is
// concerned, and every plugin job goes red.
//
// setup-golem lives in this repository, so the guarantee is checked here, in
// three parts:
//
//   - the action exports GOLEM_BOOTSTRAP in every source mode: its install
//     step runs unconditionally, and running that step's script in each mode
//     writes the designation;
//   - every workflow, Golem's own and the consumer ones (golem-*.yaml), calls
//     it as $/.github/actions/setup-golem. `$/` resolves to the repository and
//     commit of the file it appears in, so a change to the action is exercised
//     by the same run that changes it, and a consumer that pins a workflow to a
//     commit gets the action of that commit;
//   - no workflow or action reaches anything in this repository another way
//     (requireSelfReferences).
func TestSetupGolemPinIsImmutable(t *testing.T) {
	const selfRef = "$/.github/actions/setup-golem"

	requireSetupGolemDesignatesInEveryMode(t)
	requireSelfReferences(t)

	dir := filepath.Join(repoRootForGuards(t), ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("cannot read %s: %v", dir, err)
	}

	calls := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !isYAML(name) {
			continue
		}
		for _, uses := range setupGolemUses(t, filepath.Join(dir, name)) {
			calls++
			if uses != selfRef {
				t.Errorf("%s calls setup-golem as %q, want %q", name, uses, selfRef)
			}
		}
	}

	if calls == 0 {
		t.Fatal("no Golem workflow calls " + selfRef + "; either the search is wrong " +
			"or CI no longer designates a bootstrap compiler at all")
	}
}

// foreignSelfReference matches a `uses:` that names this repository without
// `$/`: `./` loads whatever is in the workspace, which in a called workflow is
// the caller's checkout, and `duplicateguid/golem/...@ref` follows a tag that
// moves independently of the calling file.
var foreignSelfReference = regexp.MustCompile(`(?m)^\s*(?:-\s+)?uses:\s*["']?(?:\./|duplicateguid/golem/)\S*`)

// requireSelfReferences checks that the workflows and actions here refer to
// each other only through `$/`.
func requireSelfReferences(t *testing.T) {
	t.Helper()
	root := filepath.Join(repoRootForGuards(t), ".github")
	checked := 0
	for _, dir := range []string{"workflows", "actions"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !isYAML(d.Name()) {
				return nil
			}
			checked++
			for _, uses := range foreignSelfReference.FindAllString(readFile(t, path), -1) {
				t.Errorf("%s: %q must be a $/ reference", path, strings.TrimSpace(uses))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("cannot walk %s: %v", dir, err)
		}
	}
	if checked == 0 {
		t.Fatalf("no workflow or action found under %s", root)
	}
}

// setupGolemUses returns every `uses:` value in a workflow that names setup-golem.
func setupGolemUses(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // path is a repository-relative workflow
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}
	var doc workflowDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("cannot parse %s: %v", path, err)
	}
	var uses []string
	for _, job := range doc.Jobs {
		for _, step := range job.Steps {
			if strings.Contains(step.Uses, "setup-golem") {
				uses = append(uses, step.Uses)
			}
		}
	}
	return uses
}

// requireSetupGolemDesignatesInEveryMode checks the action's install step runs
// unconditionally and that its script writes GOLEM_BOOTSTRAP in both modes.
func requireSetupGolemDesignatesInEveryMode(t *testing.T) {
	t.Helper()
	action := readCompositeAction(t, "setup-golem")
	install := -1
	for i, s := range action.Runs.Steps {
		if s.ID == "install" {
			install = i
		}
	}
	if install < 0 {
		t.Fatal("setup-golem has no step with id install")
	}
	step := action.Runs.Steps[install]
	if step.If != "" || step.continuesOnError() {
		t.Errorf("setup-golem install step runs `if: %s` / continue-on-error %v; it must always run and fail the job",
			step.If, step.ContinueOnError)
	}
	if !strings.Contains(step.Run, "setup-golem.sh\" install") {
		t.Errorf("setup-golem install step runs %q, want the script's install command", step.Run)
	}
	for _, mode := range []string{sourceArtifact, sourceRelease} {
		run := runSetupGolemInstall(t, mode)
		if run.err != nil {
			t.Fatalf("setup-golem install in %s mode failed: %v\n%s", mode, run.err, run.out)
		}
		if !strings.Contains(run.env, "GOLEM_BOOTSTRAP=/") {
			t.Errorf("setup-golem in %s mode does not export an absolute GOLEM_BOOTSTRAP; GITHUB_ENV:\n%s", mode, run.env)
		}
	}
}

type workflowDoc struct {
	Jobs map[string]struct {
		Steps []struct {
			Uses string `yaml:"uses"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// jobDesignatesCompiler reports whether a job establishes a designated compiler,
// either through the shared action or by exporting the variable itself.
//
// The setup-golem branch is a claim about another file, so on its own this
// would be a control that trusts what it should check. It is paired with
// TestSetupGolemPinIsImmutable, which verifies that the action exports
// GOLEM_BOOTSTRAP in every mode and that every workflow calls the copy it
// verified.
func jobDesignatesCompiler(steps []struct {
	Uses string `yaml:"uses"`
	Run  string `yaml:"run"`
},
) bool {
	for _, step := range steps {
		if strings.Contains(step.Uses, "actions/setup-golem") {
			return true
		}
		if strings.Contains(step.Run, "GOLEM_BOOTSTRAP=") {
			return true
		}
	}
	return false
}

func jobBuildsProjects(steps []struct {
	Uses string `yaml:"uses"`
	Run  string `yaml:"run"`
},
) bool {
	for _, step := range steps {
		if strings.Contains(step.Run, "gol build projects") {
			return true
		}
	}
	return false
}

// TestWorkflowsThatBuildProjectsDesignateACompiler closes the hole that the red
// CI exposed as a class rather than as one file. `gol build projects` shells
// into the build-golem-* tasks, which now refuse to run without a designated
// compiler, so a workflow that invokes it without providing one is broken
// before it starts. Checking every workflow means the next such workflow fails
// here instead of on a runner.
func TestWorkflowsThatBuildProjectsDesignateACompiler(t *testing.T) {
	dir := filepath.Join(repoRootForGuards(t), ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("cannot read %s: %v", dir, err)
	}

	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || !isYAML(entry.Name()) {
			continue
		}
		checked += assertWorkflowDesignates(t, filepath.Join(dir, entry.Name()))
	}

	if checked == 0 {
		t.Fatalf("no workflow job running `gol build projects` was found in %s; "+
			"the search is wrong, not the workflows", dir)
	}
}

func isYAML(name string) bool {
	return strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
}

// assertWorkflowDesignates returns the number of project-building jobs it checked.
func assertWorkflowDesignates(t *testing.T, path string) int {
	t.Helper()

	raw, err := os.ReadFile(path) //nolint:gosec // path is a repository-relative workflow
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}

	var doc workflowDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("cannot parse %s: %v", path, err)
	}

	checked := 0
	for jobName, job := range doc.Jobs {
		if !jobBuildsProjects(job.Steps) {
			continue
		}
		checked++
		if jobDesignatesCompiler(job.Steps) {
			continue
		}
		t.Errorf("%s: job %q runs `gol build projects` without designating a compiler. "+
			"That shells into the build-golem-* tasks, which refuse to run without one. "+
			"Use the setup-golem action, or export GOLEM_BOOTSTRAP explicitly.",
			filepath.Base(path), jobName)
	}
	return checked
}

// artifactDirFlag is how a build task states where the binary must land instead
// of leaving it to the compiler's default.
const artifactDirFlag = "--artifact-dir"

// selfHostingBuild is the command shape that makes golem compile golem.
const selfHostingBuild = "build go "

// flagValue returns the argument following want in a whitespace-separated
// command body, and reports whether the flag was present with an argument.
func flagValue(text, want string) (string, bool) {
	fields := strings.Fields(text)
	for i, field := range fields {
		if field != want {
			continue
		}
		if i+1 >= len(fields) {
			return "", false
		}
		return fields[i+1], true
	}
	return "", false
}

// TestSelfHostingBuildPinsItsArtifactDir fails when a task compiles the CLI
// without stating where the artifact goes.
//
// This is an INTERACTION defect, not a single missing control, which is why it
// gets its own test rather than a line in an existing one. `generates:` NAMES
// the artifact path; it has never CONTROLLED it. The compiler picks the real
// location, and that default is a property of whichever binary bootstraps the
// build — it has differed between releases (artifacts/go/<name> in some,
// artifacts/projects/<name> in others).
//
// So a pinned bootstrap whose default disagrees with `generates:` produces a
// build that EXITS 0 while writing the binary where integration:local does not
// read, and `method: none` is precisely the thing that stops the mismatch being
// noticed. The failure then surfaces one step later as "no such file" from the
// test run, pointing at the wrong culprit.
//
// Passing the flag makes the declaration and the behaviour agree by
// construction rather than by coincidence, and this test fails if a future
// bootstrap bump quietly reintroduces the dependence on a default.
func TestSelfHostingBuildPinsItsArtifactDir(t *testing.T) {
	doc := loadRootTaskfile(t)

	checked := 0
	for name, entry := range doc.Tasks {
		text := cmdText(t, entry)
		if !strings.Contains(text, bootstrapRef) || !strings.Contains(text, selfHostingBuild) {
			continue
		}
		checked++
		assertArtifactDirPinned(t, name, text, entry.Generates)
	}

	if checked == 0 {
		t.Fatalf("no task was found running %q with %s; the scan is wrong, not the taskfile",
			selfHostingBuild, bootstrapRef)
	}
}

// assertArtifactDirPinned checks one task's build command against its own
// `generates:` declaration.
func assertArtifactDirPinned(t *testing.T, task, text string, generates []string) {
	t.Helper()

	dir, ok := flagValue(text, artifactDirFlag)
	if !ok {
		t.Errorf("task %q compiles the CLI without %s, so the artifact lands wherever the "+
			"pinned bootstrap happens to default. That default moved between releases "+
			"(artifacts/go/<name> -> artifacts/projects/<name>), so this works by coincidence "+
			"and breaks silently on a bootstrap bump: the build still exits 0 and the binary "+
			"is simply not where the test suite reads it.", task, artifactDirFlag)
		return
	}

	if len(generates) == 0 {
		return
	}

	cleaned := filepath.Clean(strings.TrimPrefix(dir, "./"))
	for _, gen := range generates {
		if filepath.Clean(gen) == cleaned {
			return
		}
	}
	t.Errorf("task %q passes %s %q but declares generates: %v. A declaration that names one "+
		"path while the build writes another is the mismatch this flag exists to remove.",
		task, artifactDirFlag, dir, generates)
}

// logicalLines splits shell text into logical lines, joining backslash
// continuations first.
//
// Without the join this scan silently misses the most likely violation of all.
// The download is already wrapped:
//
//	gh release download "$VERSION" \
//	  --repo duplicateguid/golem --pattern gol --output "$TMP"
//
// so the line carrying --output begins with "--repo", and a scan keyed on the
// first word of a physical line never sees a command there at all. Measured:
// before this join, pointing --output at the live path was not detected.
func logicalLines(text string) []string {
	joined := strings.ReplaceAll(text, "\\\n", " ")
	return strings.Split(joined, "\n")
}

// writesDestDirectly reports whether a logical line invokes cmd with dest as one
// of its arguments, i.e. that command writes the live compiler path in place.
// Words are compared whole so a match cannot come from dest appearing inside a
// longer path or a message.
func writesDestDirectly(text, cmd, dest string) bool {
	for _, line := range logicalLines(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != cmd {
			continue
		}
		for _, field := range fields[1:] {
			if strings.Trim(field, `"'`) == dest {
				return true
			}
		}
	}
	return false
}

// outputFlagRE matches the flags that name an output file: -o (also at the end
// of a short-flag cluster such as -fsSLo) and --output.
var outputFlagRE = regexp.MustCompile(`^(-[A-Za-z]*o|--output)$`)

// outputsToDest reports whether any logical line passes dest to an output flag,
// wherever the command starts on that line: `if curl -o`, `(cd x && go build -o`.
func outputsToDest(text, dest string) bool {
	for _, line := range logicalLines(text) {
		fields := strings.Fields(strings.NewReplacer(`"`, "", `'`, "").Replace(line))
		for i, field := range fields {
			if field == "-o"+dest || field == "--output="+dest {
				return true
			}
			if outputFlagRE.MatchString(field) && i+1 < len(fields) && strings.TrimRight(fields[i+1], ");") == dest {
				return true
			}
		}
	}
	return false
}

// TestOutputsToDest proves the output-flag scan sees the writers the bootstrap
// task uses, including on lines that do not start with the command.
func TestOutputsToDest(t *testing.T) {
	tests := []struct {
		name, text string
		want       bool
	}{
		{"curl after an assignment", `CODE="$(curl -fsSL -o "$DEST" -w x "$URL")" || RC=$?`, true},
		{"curl in a condition", `if curl -fsSL --output "$DEST" "$URL"; then`, true},
		{"curl clustered flag", `curl -fsSLo "$DEST" "$URL"`, true},
		{"curl attached value", `curl --output="$DEST" "$URL"`, true},
		{"go build in a subshell", "(cd p && CGO_ENABLED=0 go build \\\n  -ldflags x \\\n  -o \"$DEST\" .)", true},
		{"go build attached value", `go build -o"$DEST" .`, true},
		{"staged write", `curl -o "$TMP" "$URL" && mv -f "$TMP" "$DEST"`, false},
		{"longer path", `curl -o "$DEST.part" "$URL"`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := outputsToDest(tc.text, "$DEST"); got != tc.want {
				t.Errorf("outputsToDest(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

// redirectsToDest reports whether any logical line redirects stdout onto dest.
func redirectsToDest(text, dest string) bool {
	for _, line := range logicalLines(text) {
		for _, form := range []string{"> " + dest, ">" + dest} {
			if strings.Contains(strings.ReplaceAll(line, `"`, ""),
				strings.ReplaceAll(form, `"`, "")) {
				return true
			}
		}
	}
	return false
}

// TestBootstrapInstallsByAtomicRename fails when the bootstrap task installs the
// compiler by writing the live path instead of renaming a staged file onto it.
//
// This is the defect originally diagnosed, and until now nothing
// but a comment held it. Measured, not argued — a binary is executing at ./busy:
//
//	cp ./replacement ./busy   -> cp: cannot create regular file './busy':
//	                             Text file busy   (exit 1)
//	mv ./tmpnew     ./busy    -> exit 0
//
// The kernel refuses to open a running executable for writing (ETXTBSY), so any
// command that TRUNCATES the destination — cp, install, gh release download
// --output "$DEST", a > redirect — fails whenever another worktree is mid-build,
// and fails at a moment that has nothing to do with the change under test.
// rename(2) does not touch the old inode at all: it swaps the directory entry,
// the running build keeps the file it already opened, and the next build gets
// the new one.
//
// That is the whole reason six sessions can run `task bootstrap` at the same
// time on one machine. It reads as an incidental implementation choice, which is
// exactly why it needs a test: "download straight to the destination" is a
// shorter, obviously-equivalent-looking edit that reintroduces the original bug
// in the task whose purpose is to eliminate it.
func TestBootstrapInstallsByAtomicRename(t *testing.T) {
	doc := loadRootTaskfile(t)

	entry, ok := doc.Tasks["bootstrap"]
	if !ok {
		t.Fatal("the root taskfile declares no bootstrap task; the scan is wrong, not the taskfile")
	}
	text := cmdText(t, entry)

	const dest = "$DEST"
	if !strings.Contains(text, dest) {
		t.Fatalf("bootstrap does not stage through a %s variable, so this test cannot tell "+
			"which writes land on the live compiler path", dest)
	}

	// Every way of putting bytes at a path. Each either replaces the inode
	// (safe) or truncates it (ETXTBSY under a concurrent build).
	tests := []struct {
		name   string
		cmd    string
		reason string
	}{
		{
			name:   "copy",
			cmd:    "cp",
			reason: "cp truncates the destination and fails with Text file busy while another worktree is building",
		},
		{
			name:   "install",
			cmd:    "install",
			reason: "install truncates the destination just as cp does",
		},
		{
			name:   "download",
			cmd:    "gh",
			reason: "downloading straight to the destination truncates it, and leaves an unverified binary at the live path while the transfer is in flight",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if writesDestDirectly(text, tc.cmd, dest) {
				t.Errorf("bootstrap writes %s with %q: %s. Stage to a temp file in the same "+
					"directory and mv it into place instead.", dest, tc.cmd, tc.reason)
			}
		})
	}

	t.Run("output-flag", func(t *testing.T) {
		if outputsToDest(text, dest) {
			t.Errorf("bootstrap passes %s to -o/--output, which truncates the live compiler "+
				"path. Stage to a temp file and mv it into place instead.", dest)
		}
	})

	// Mutate each real writer (the curl download and the go build) in turn: the
	// scan must notice, or the check above passes for the wrong reason.
	t.Run("output-flag-mutation", func(t *testing.T) {
		const staged = `-o "$TMP"`
		parts := strings.Split(text, staged)
		if len(parts) != 3 {
			t.Fatalf("expected the download and the source build to write %s, found %d", staged, len(parts)-1)
		}
		for i := 1; i < len(parts); i++ {
			mutated := strings.Join(parts[:i], staged) + `-o "` + dest + `"` + strings.Join(parts[i:], staged)
			if !outputsToDest(mutated, dest) {
				t.Errorf("writer %d pointed at %s was not detected", i, dest)
			}
		}
	})

	// The same for the authenticated gh download, which names its output
	// with --output.
	t.Run("gh-output-mutation", func(t *testing.T) {
		const staged = `--output "$TMP"`
		if strings.Count(text, staged) != 1 {
			t.Fatalf("expected the gh download to write %s once, found %d", staged, strings.Count(text, staged))
		}
		if !outputsToDest(strings.Replace(text, staged, `--output "`+dest+`"`, 1), dest) {
			t.Error("the gh download pointed at " + dest + " was not detected")
		}
	})

	t.Run("redirect", func(t *testing.T) {
		if redirectsToDest(text, dest) {
			t.Errorf("bootstrap redirects output onto %s, which truncates the live compiler "+
				"path. Stage to a temp file and mv it into place instead.", dest)
		}
	})

	t.Run("atomic-rename", func(t *testing.T) {
		if !writesDestDirectly(text, "mv", dest) {
			t.Errorf("bootstrap never renames a staged file onto %s. Atomic rename is what "+
				"lets six worktrees on one machine bootstrap concurrently while builds are "+
				"running; without it the install races every reader.", dest)
		}
	})
}
