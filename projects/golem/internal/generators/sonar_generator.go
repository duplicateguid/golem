package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"charm.land/huh/v2"
	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// sonarPropertiesFile is the repo-root filename managed by this generator.
const sonarPropertiesFile = "sonar-project.properties"

// sonarSectionName is the golem:generated section name wrapping the managed
// sonar keys, so drift/severity classify the block by this stable key.
const sonarSectionName = "sonar-managed-keys"

// originRemoteURLFn resolves the git origin remote URL for the Sonar project
// key and the default image vendor. It is a package-level variable so tests can
// stub it.
var originRemoteURLFn = func(root string) string {
	url, _ := version.NewGitClient(root).RemoteURL()
	return url
}

// SonarGenerator creates or updates sonar-project.properties in the repo root.
type SonarGenerator struct {
	ctx       *WizardContext
	confirmed bool
}

// NewSonarGenerator creates a SonarGenerator.
func NewSonarGenerator(ctx *WizardContext) *SonarGenerator {
	return &SonarGenerator{ctx: ctx}
}

func (g *SonarGenerator) Name() string { return "SonarQube Properties" }

func (g *SonarGenerator) Description() string {
	return "Creates or updates sonar-project.properties with the\nsources, tests, and coverage paths for your projects."
}

func (g *SonarGenerator) Requires() []string { return nil }

func (g *SonarGenerator) Detect(_ string) bool {
	return len(g.ctx.Projects) > 0
}

func (g *SonarGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *SonarGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Generate/update sonar-project.properties?").
		Description("Sets sonar.sources, sonar.tests, exclusions, and Go coverage paths from your projects.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *SonarGenerator) Generate(root string) error {
	if !g.confirmed {
		return nil
	}

	content, err := g.renderContent(root)
	if err != nil {
		return err
	}

	path := filepath.Join(root, sonarPropertiesFile)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return fmt.Errorf("writing %s: %w", sonarPropertiesFile, err)
	}
	return nil
}

// Render renders the sonar-project.properties merge result to memory without
// writing. The Content is the full file the merge would produce (new file, or
// existing file plus any missing managed keys), and Reference is the pristine
// managed block the merge result cannot serve as — see managed_reference.go.
func (g *SonarGenerator) Render(root string) ([]RenderedFile, error) {
	content, err := g.renderContent(root)
	if err != nil {
		return nil, err
	}
	file := newRenderedFile(sonarPropertiesFile, []byte(content), WriteModeMerge, KindSonar)
	file.Reference = g.referenceSections()
	return []RenderedFile{file}, nil
}

// referenceSections returns the PRISTINE managed block: every golem-managed
// sonar key at its template value, rendered from the detected projects alone and
// never from the file on disk.
//
// It is what makes a corrupted value inside the managed block detectable at all.
// mergeSonarProperties records a managed key as `seen` when the key appears
// anywhere in the file, whatever its value, so `sonar.sources=WRONG` suppressed
// the key from missingSonarKeyLines and the merge result was byte-identical to
// the damaged file — golem reported the workspace up to date while SonarQube
// analysed the wrong tree.
func (g *SonarGenerator) referenceSections() []ManagedSection {
	return []ManagedSection{{
		Name:    sonarSectionName,
		Version: markerVersion(g.ctx),
		Content: sonarKeyLines(g.managedKeys()),
	}}
}

// renderContent computes the sonar-project.properties content for the repo at
// root: a fresh file when none exists, otherwise the non-destructive merge of
// the managed keys into the existing file. It reads the existing file but never
// writes.
func (g *SonarGenerator) renderContent(root string) (string, error) {
	path := filepath.Join(root, sonarPropertiesFile)
	managed := g.managedKeys()

	exists, err := PathExists(path)
	if err != nil {
		return "", err
	}
	if !exists {
		return newSonarProperties(g.deriveProjectKey(root), managed, markerVersion(g.ctx)), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", sonarPropertiesFile, err)
	}
	return mergeSonarProperties(string(data), managed, markerVersion(g.ctx)), nil
}

// sonarKV is an ordered sonar property key/value pair.
type sonarKV struct {
	key   string
	value string
}

// managedKeys returns the golem-managed sonar properties derived from the
// detected projects. The order here is the order they are written/appended.
func (g *SonarGenerator) managedKeys() []sonarKV {
	projectsDir := g.ctx.dirs().Projects
	projectPaths := make([]string, 0, len(g.ctx.Projects))
	for _, p := range g.ctx.Projects {
		projectPaths = append(projectPaths, projectsDir+"/"+p)
	}
	sources := strings.Join(projectPaths, ",")

	// Detect each project's language once and reuse it for both the exclusion
	// globs and the Go coverage paths, avoiding a second filesystem probe.
	projLangs := g.projectLanguages()

	kvs := []sonarKV{
		{"sonar.sources", sources},
		{"sonar.tests", sources},
	}

	if excl := g.sonarExclusions(projLangs); excl != "" {
		kvs = append(kvs, sonarKV{"sonar.exclusions", excl})
	}

	if cov := g.goCoveragePaths(projLangs); cov != "" {
		kvs = append(kvs, sonarKV{"sonar.go.coverage.reportPaths", cov})
	}
	if cov := g.tsCoveragePaths(projLangs); cov != "" {
		kvs = append(kvs, sonarKV{"sonar.javascript.lcov.reportPaths", cov})
	}
	return kvs
}

// sonarLanguageOrder fixes the order in which per-language exclusion groups are
// emitted so the generated file is deterministic regardless of project order.
var sonarLanguageOrder = []builder.BuildLanguage{
	builder.LanguageGo,
	builder.LanguageJava,
	builder.LanguageDotnet,
	builder.LanguagePython,
	builder.LanguagePnpm,
}

// languageExclusions returns the sonar.exclusions globs that should be excluded
// from analysis for a given build language: generated, test, or build-output
// artifacts that are not first-class source. An unrecognised language
// contributes no globs, so a non-Go repo never inherits Go-specific patterns.
func languageExclusions(projectsDir string, lang builder.BuildLanguage) []string {
	switch lang {
	case builder.LanguageGo:
		return []string{
			projectsDir + "/**/*_test.go",
			projectsDir + "/**/*_mock.go",
			projectsDir + "/**/testdata/**",
		}
	case builder.LanguageJava:
		return []string{projectsDir + "/**/target/**"}
	case builder.LanguageDotnet:
		return []string{projectsDir + "/**/bin/**", projectsDir + "/**/obj/**"}
	case builder.LanguagePython:
		return []string{projectsDir + "/**/__pycache__/**", projectsDir + "/**/*.pyc"}
	case builder.LanguagePnpm:
		return []string{
			projectsDir + "/**/node_modules/**",
			projectsDir + "/**/dist/**",
			projectsDir + "/**/coverage/**",
			projectsDir + "/**/.pnpm-store/**",
		}
	case builder.LanguageUnknown:
		// No language-specific build or cache artifacts to exclude.
	}
	return nil
}

// sonarExclusions builds the comma-joined sonar.exclusions value as the union
// of the exclusion globs for every language actually detected among the
// projects, in sonarLanguageOrder. The per-language glob sets are disjoint and
// each language is visited at most once, so no de-duplication is required. It
// returns an empty string when no recognised language is present, so the key is
// omitted rather than emitting irrelevant patterns.
func (g *SonarGenerator) sonarExclusions(projLangs map[string]builder.BuildLanguage) string {
	present := make(map[builder.BuildLanguage]bool, len(projLangs))
	for _, lang := range projLangs {
		present[lang] = true
	}
	var patterns []string
	for _, lang := range sonarLanguageOrder {
		if present[lang] {
			patterns = append(patterns, languageExclusions(g.ctx.dirs().Projects, lang)...)
		}
	}
	return strings.Join(patterns, ",")
}

// projectLanguages detects the build language of every project once, returning
// a project-name -> language map reused for both exclusions and coverage paths
// so sonar generation probes the filesystem a single time per project.
func (g *SonarGenerator) projectLanguages() map[string]builder.BuildLanguage {
	langs := make(map[string]builder.BuildLanguage, len(g.ctx.Projects))
	for _, p := range g.ctx.Projects {
		lang, _ := builder.DetectProjectLanguage(filepath.Join(g.ctx.Root, g.ctx.dirs().Projects, p))
		langs[p] = lang
	}
	return langs
}

// goCoveragePaths returns the comma-joined coverage report paths for every
// detected Go project, or an empty string when no Go projects are present.
func (g *SonarGenerator) goCoveragePaths(projLangs map[string]builder.BuildLanguage) string {
	var paths []string
	for _, p := range g.ctx.Projects {
		if projLangs[p] == builder.LanguageGo {
			paths = append(paths, fmt.Sprintf("artifacts/projects/%s/test-results/*coverage.out", p))
		}
	}
	return strings.Join(paths, ",")
}

// tsCoveragePaths returns the comma-joined LCOV report paths for every
// detected pnpm/Node project, or an empty string when no pnpm projects are
// present. The paths follow the Jest/Vitest convention of writing coverage to
// artifacts/projects/<name>/test-results/lcov.info.
func (g *SonarGenerator) tsCoveragePaths(projLangs map[string]builder.BuildLanguage) string {
	var paths []string
	for _, p := range g.ctx.Projects {
		if projLangs[p] == builder.LanguagePnpm {
			paths = append(paths, fmt.Sprintf("artifacts/projects/%s/test-results/lcov.info", p))
		}
	}
	return strings.Join(paths, ",")
}

// projectKeySeparator joins the owner and repository in sonar.projectKey.
const projectKeySeparator = ":"

// deriveProjectKey returns "<owner>:<repo>" from the git origin remote. It is
// the bare repository name when the remote names no owner, and the repository
// directory base name when no remote is configured.
func (g *SonarGenerator) deriveProjectKey(root string) string {
	remote := originRemoteURLFn(root)
	repo := repoFromRemote(remote)
	if repo == "" {
		return filepath.Base(root)
	}
	if owner := ownerFromRemote(remote); owner != "" {
		return owner + projectKeySeparator + repo
	}
	return repo
}

// trimRemote strips the whitespace, trailing slashes and ".git" suffix a git
// remote URL may carry.
func trimRemote(remote string) string {
	remote = strings.TrimRight(strings.TrimSpace(remote), "/")
	return strings.TrimRight(strings.TrimSuffix(remote, ".git"), "/")
}

// repoFromRemote extracts the repository name from a git remote URL, handling
// both https (github.com/owner/repo) and scp (git@github.com:owner/repo) forms.
func repoFromRemote(remote string) string {
	remote = trimRemote(remote)
	if idx := strings.LastIndexAny(remote, "/:"); idx >= 0 {
		return remote[idx+1:]
	}
	return ""
}

// ownerFromRemote returns the path segment before the repository name of a
// hosted git remote URL, or "" when the remote names no owner (no remote, a
// local path or a repository at the host root).
func ownerFromRemote(remote string) string {
	segments := strings.Split(strings.Trim(hostedRepoPath(trimRemote(remote)), "/"), "/")
	if len(segments) < 2 {
		return ""
	}
	return segments[len(segments)-2]
}

// hostedRepoPath returns the path part of a URL (scheme://host/path) or scp
// (user@host:path) remote. A file URL or local path has no owner, so it
// returns "".
func hostedRepoPath(remote string) string {
	if scheme, rest, ok := strings.Cut(remote, "://"); ok {
		if scheme == "file" {
			return ""
		}
		_, path, _ := strings.Cut(rest, "/")
		return path
	}
	host, path, ok := strings.Cut(remote, ":")
	if !ok || strings.Contains(host, "/") {
		return ""
	}
	return path
}

// newSonarProperties renders a fresh sonar-project.properties file. The managed
// keys are wrapped in a golem:generated section so drift/severity can classify
// them by section name.
func newSonarProperties(projectKey string, managed []sonarKV, version string) string {
	var b strings.Builder
	b.WriteString("# Generated by golem.\n")
	b.WriteString("# Golem adds any missing managed keys on re-run but never overwrites edits you make.\n\n")
	if projectKey != "" {
		b.WriteString("sonar.projectKey=" + projectKey + "\n\n")
	}
	b.WriteString(wrapBlockSection(MarkerStyleHash, "", sonarSectionName, version, sonarKeyLines(managed)))
	return b.String()
}

// sonarKeyLines renders the managed key/value pairs as newline-terminated
// property lines.
func sonarKeyLines(managed []sonarKV) string {
	var b strings.Builder
	for _, m := range managed {
		b.WriteString(m.key + "=" + m.value + "\n")
	}
	return b.String()
}

// mergeSonarProperties updates an existing file non-destructively: every line
// already present (comments, blanks, custom keys, and managed keys alike) is
// preserved exactly as written. Managed keys that are entirely absent are folded
// into the file's single golem:generated block, which is created when the file
// has none. Golem never overwrites a value the user has set, so a hand-tuned
// file is left untouched. Marker lines are ordinary comments, so an
// already-wrapped file round-trips byte-for-byte.
//
// The managed region is rendered as ONE block holding the full union (see
// managed_block.go). Appending a second block of the same name — the older
// behaviour — broke the section-level invariant that drift detection and
// mandatory/suggested apply both rely on, so a subsequent
// `gol update workspace` destroyed the managed keys and never converged.
func mergeSonarProperties(existing string, managed []sonarKV, version string) string {
	managedSet := make(map[string]string, len(managed))
	for _, m := range managed {
		managedSet[m.key] = m.value
	}

	lines := strings.Split(existing, "\n")
	var out []string
	seen := make(map[string]bool)

	for i := 0; i < len(lines); {
		i = appendSonarEntry(lines, i, managedSet, seen, &out)
	}

	return upsertManagedBlock(strings.Join(out, "\n"), MarkerStyleHash, sonarSectionName, version,
		missingSonarKeyLines(managed, seen))
}

// appendSonarEntry copies the logical entry starting at index i to out exactly
// as written, recording managed keys it encounters as seen so they are not
// re-appended, and returns the next index to read.
func appendSonarEntry(lines []string, i int, managedSet map[string]string, seen map[string]bool, out *[]string) int {
	line := lines[i]
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
		*out = append(*out, line)
		return i + 1
	}

	end := i
	for isContinuation(lines[end]) && end+1 < len(lines) {
		end++
	}

	key := propertyKey(line)
	if _, ok := managedSet[key]; ok {
		seen[key] = true
	}
	*out = append(*out, lines[i:end+1]...)
	return end + 1
}

// missingSonarKeyLines returns the `key=value` lines for every managed key that
// the merge did not find anywhere in the existing file, in manifest order. They
// are the lines folded into the file's single golem:generated block.
func missingSonarKeyLines(managed []sonarKV, seen map[string]bool) []string {
	var missing []string
	for _, m := range managed {
		if !seen[m.key] {
			missing = append(missing, m.key+"="+m.value)
		}
	}
	return missing
}

// propertyKey returns the trimmed key portion of a properties line, splitting
// on the first '=' or ':' separator.
func propertyKey(line string) string {
	idx := strings.IndexAny(line, "=:")
	if idx < 0 {
		return strings.TrimSpace(line)
	}
	return strings.TrimSpace(line[:idx])
}

// isContinuation reports whether a physical line continues onto the next via an
// odd number of trailing backslashes.
func isContinuation(line string) bool {
	count := 0
	for i := len(line) - 1; i >= 0 && line[i] == '\\'; i-- {
		count++
	}
	return count%2 == 1
}
