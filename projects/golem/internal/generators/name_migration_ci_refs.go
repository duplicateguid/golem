// Package generators — name_migration_ci_refs.go describes the two sides of the
// CI move the name migration makes (name_migration_ci.go): the references to
// the old shared repositories, and what Golem's reusable workflows accept.
package generators

import (
	"regexp"
	"slices"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

const (
	// sharedRepo holds Golem's reusable workflows and composite actions.
	sharedRepo = "duplicateguid/golem"

	// The kinds of reusable workflow, as their file names end.
	ciKind             = "ci"
	docsKind           = "docs"
	buildProjectsKind  = "build-projects"
	buildDockerKind    = "build-docker"
	buildHelmKind      = "build-helm"
	publishHelmKind    = "publish-helm"
	publishReleaseKind = "publish-release"

	// The composite actions the move calls.
	versionAction = productName + "-version"
	setupAction   = "setup-golem"

	// The workflow inputs the move reads or writes.
	golemVersionInput       = "golem-version"
	golemSourceInput        = "golem-source"
	runsOnInput             = "runs-on"
	publishInput            = "publish"
	imageRegistryInput      = "image-registry"
	hasProjectsInput        = "has-projects"
	postBuildImagesInput    = "post-build-images-task"
	publishImagesRefInput   = "publish-images-ref"
	chartRegistryInput      = "chart-registry"
	chartDriftCheckInput    = "chart-drift-check"
	releaseFilesInput       = "release-files"
	docsPathInput           = "docs-path"
	miseInput               = "mise"
	prereleaseRegistryInput = "prerelease-registry"
	releaseRegistryInput    = "release-registry"
	githubTokenInput        = "github-token"

	// golemTokenSecret is the only secret a reusable workflow declares.
	golemTokenSecret = "GOLEM_TOKEN"

	// The token scopes and levels of the callers' permissions.
	actionsScope  = "actions"
	contentsScope = "contents"
	packagesScope = "packages"
	pagesScope    = "pages"
	idTokenScope  = "id-token"
	readLevel     = "read"
	writeLevel    = "write"
)

// scopeGrant is one token permission a called workflow needs.
type scopeGrant struct{ scope, level string }

// reusableTarget is what a caller of one reusable workflow may and must pass.
type reusableTarget struct {
	// inputs are the workflow_call inputs the workflow declares.
	inputs []string
	// token is whether it declares the golemTokenSecret.
	token bool
	// permissions are what the caller has to grant, in the order golem renders
	// them.
	permissions []scopeGrant
}

// installInputs are the inputs every workflow that installs gol declares.
var installInputs = []string{golemVersionInput, golemSourceInput, runsOnInput}

// reusableTargets describes Golem's reusable workflows by kind; a test holds it
// to the workflow files.
var reusableTargets = map[string]reusableTarget{
	ciKind: {
		inputs: slices.Concat(installInputs, []string{
			publishInput, chartDriftCheckInput, postBuildImagesInput, imageRegistryInput,
			chartRegistryInput, publishImagesRefInput, releaseFilesInput, miseInput, "docs",
			docsPathInput,
		}),
		token: true,
		permissions: []scopeGrant{
			{actionsScope, writeLevel}, {contentsScope, writeLevel}, {packagesScope, writeLevel},
			{pagesScope, writeLevel}, {idTokenScope, writeLevel},
		},
	},
	buildProjectsKind: {
		inputs:      slices.Concat(installInputs, []string{miseInput}),
		token:       true,
		permissions: []scopeGrant{{actionsScope, writeLevel}, {contentsScope, readLevel}},
	},
	buildDockerKind: {
		inputs: slices.Concat(installInputs, []string{
			hasProjectsInput, postBuildImagesInput, imageRegistryInput, publishImagesRefInput, publishInput,
		}),
		token: true,
		permissions: []scopeGrant{
			{actionsScope, writeLevel}, {contentsScope, readLevel}, {packagesScope, writeLevel},
		},
	},
	buildHelmKind: {
		inputs: slices.Concat(installInputs,
			[]string{hasProjectsInput, "expect-chart-inputs", chartDriftCheckInput}),
		token:       true,
		permissions: []scopeGrant{{actionsScope, writeLevel}, {contentsScope, readLevel}},
	},
	publishHelmKind: {
		inputs: slices.Concat(installInputs, []string{chartRegistryInput}),
		token:  true,
		permissions: []scopeGrant{
			{actionsScope, readLevel}, {contentsScope, readLevel}, {packagesScope, writeLevel},
		},
	},
	publishReleaseKind: {
		inputs: slices.Concat(installInputs,
			[]string{hasProjectsInput, "expect-project-artifacts", releaseFilesInput}),
		token:       true,
		permissions: []scopeGrant{{actionsScope, readLevel}, {contentsScope, writeLevel}},
	},
	docsKind: {inputs: []string{runsOnInput, "deploy", docsPathInput, "hugo-version", "pagefind-version", "fail-on-warnings"}},
}

// reusableWorkflowRef is the reference to Golem's reusable workflow of kind.
func reusableWorkflowRef(kind string) string {
	return sharedRepo + "/" + workflowsDir + productName + "-" + kind + ".yaml@" + ReusableCIRef
}

// compositeActionRef is the reference to Golem's composite action name.
func compositeActionRef(name string) string {
	return sharedRepo + "/.github/actions/" + name + "@" + ReusableCIRef
}

const (
	// oldSharedRepos matches the names of the shared repositories golem's CI no
	// longer calls.
	oldSharedRepos = `(?:orion-actions|orion-workflows|org-actions)`
	// toolNames matches both names the old shared workflows carried.
	toolNames = `(?:` + PreviousName + `|` + productName + `)`
)

var (
	// oldSharedRe matches a reference to an old shared repository.
	oldSharedRe = regexp.MustCompile(`(?:^|[\s/"'=:\[{,])` + oldSharedRepos + `(?:$|[\s/"'@\]},])`)

	// usesKeyRe matches the key calling a workflow or an action, in block or
	// flow style.
	usesKeyRe = regexp.MustCompile(`(?:^[ \t]*(?:-[ \t]+)?|[{,][ \t]*)["']?uses["']?[ \t]*:`)

	// oldWorkflowRefRe matches an old shared workflow; group 1 is its kind and
	// group 2 the version.
	oldWorkflowRefRe = regexp.MustCompile(`^[\w.-]+/orion-workflows/\.github/workflows/` + toolNames +
		`-([a-z0-9-]+)\.yaml@(.*)$`)

	// oldActionRefRe matches an old shared action the move replaces: group 1 is
	// the version action, group 2 the version. Without group 1 it installs the
	// tool.
	oldActionRefRe = regexp.MustCompile(`^[\w.-]+/orion-actions/actions/(?:` + toolNames + `-(version)|` +
		toolNames + `-install|setup-` + toolNames + `)@(.*)$`)

	// oldRunnerImageRe matches the runner image of either name.
	oldRunnerImageRe = regexp.MustCompile(`^ghcr\.io/(?:[\w.-]+/)+` + toolNames + `-runner(?:[:@].*)?$`)

	// previousRunnerRefRe matches a runner image reference of the previous
	// tool's current series, which follows releases.
	previousRunnerRefRe = regexp.MustCompile(`ghcr\.io/[\w.-]+/` + PreviousName + `/` + PreviousName +
		`-runner:` + previousRunnerImageTag + `($|[\s"'#])`)

	// previousCIRefRe matches a CI reference that still names the previous tool.
	previousCIRefRe = regexp.MustCompile(oldSharedRepos + `/[^\s"']*` + PreviousName +
		`|ghcr\.io/[^\s"']*` + PreviousName + `-runner`)

	floatingRefRe = regexp.MustCompile(`^(?:v?\d+|\d+-latest)$`)

	// releaseLineRe matches the versions of the current release line setup-golem
	// installs.
	releaseLineRe = regexp.MustCompile(`^v?` + strings.TrimSuffix(GolemVersionLine, "-latest") +
		`(?:-latest|\.\d+-latest|\.\d+\.\d+)$`)
)

// golemRunnerRef is the current runner image reference.
const golemRunnerRef = builder.ImageRegistryPrefix + "golem-runner:" + GolemVersionLine

// golemReleaseLine returns the golem version that replaces version, a runner
// image tag or a tool version of an old caller.
func golemReleaseLine(version string) (string, bool) {
	if version == previousRunnerImageTag {
		return GolemVersionLine, true
	}
	return version, releaseLineRe.MatchString(version)
}

// codeOf returns line without its line ending and comment.
func codeOf(line string) string {
	line = strings.TrimRight(line, "\r\n")
	if strings.HasPrefix(strings.TrimSpace(line), "#") {
		return ""
	}
	code, _, _ := strings.Cut(line, " #")
	return code
}

// namesOldShared reports whether line refers to an old shared repository
// outside a comment.
func namesOldShared(line string) bool {
	return oldSharedRe.MatchString(codeOf(line))
}

// callsOldShared reports whether content calls a workflow or an action of an
// old shared repository.
func callsOldShared(content string) bool {
	return slices.ContainsFunc(splitKeepNewlines(content), func(line string) bool {
		return usesKeyRe.MatchString(line) && namesOldShared(line)
	})
}
