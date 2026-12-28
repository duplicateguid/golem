package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"charm.land/huh/v2"
)

// GitignoreGenerator appends required entries to .gitignore.
type GitignoreGenerator struct {
	ctx       *WizardContext
	confirmed bool
}

// requiredGitignoreEntries lists paths that golem must ensure are
// present in .gitignore. Both Generate and detectExisting reference this
// slice so they stay in sync.
var requiredGitignoreEntries = []string{
	"artifacts/",
	"logs/",
	"docs/public/",
	"docs/resources/_gen/",
	"docs/.hugo_build.lock",
	// A committed go.sum would keep a docs site on one theme release.
	"docs/go.sum",
}

// gitignoreSectionName is the golem:generated section name wrapping the block
// of golem-managed ignore entries.
const gitignoreSectionName = "gitignore-entries"

// NewGitignoreGenerator creates a GitignoreGenerator. ctx supplies the marker
// version stamp for the golem:generated block; it may be nil.
func NewGitignoreGenerator(ctx *WizardContext) *GitignoreGenerator {
	return &GitignoreGenerator{ctx: ctx}
}

func (g *GitignoreGenerator) Name() string { return ".gitignore Updates" }

func (g *GitignoreGenerator) Description() string {
	return "Ensures build artifacts and generated files are excluded\nfrom version control."
}

func (g *GitignoreGenerator) Requires() []string { return nil }

func (g *GitignoreGenerator) Detect(_ string) bool { return true }

func (g *GitignoreGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *GitignoreGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Update .gitignore?").
		Description("Ensures artifacts/, logs/, and docs build files are ignored.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *GitignoreGenerator) Generate(root string) error {
	if !g.confirmed {
		return nil
	}

	gitignorePath := filepath.Join(root, gitignoreFile)

	existing, err := readGitignore(gitignorePath)
	if err != nil {
		return err
	}

	content, toAdd := renderGitignoreContent(existing, markerVersion(g.ctx))
	if content == existing {
		PrintInfo("All required .gitignore entries already present")
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(gitignorePath), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(gitignorePath, []byte(content), 0644); err != nil {
		return err
	}

	if len(toAdd) > 0 {
		PrintStatus(fmt.Sprintf("Added to .gitignore: %v", toAdd))
	} else {
		PrintStatus("Collapsed a duplicated golem:generated block in .gitignore")
	}
	return nil
}

// Render renders the merged .gitignore to memory without writing.
//
// The artifact is ALWAYS returned, even when the merge would leave the on-disk
// bytes untouched. Returning nothing on a no-op made the file's presence in the
// render plan a function of the file on disk, so drift, eject and the severity
// classifier could not see a clean .gitignore at all — and its pristine
// Reference was never published (see managed_reference.go). A no-op is expressed
// as Content byte-identical to the file on disk.
func (g *GitignoreGenerator) Render(root string) ([]RenderedFile, error) {
	gitignorePath := filepath.Join(root, gitignoreFile)
	existing, err := readGitignore(gitignorePath)
	if err != nil {
		return nil, err
	}
	content, _ := renderGitignoreContent(existing, markerVersion(g.ctx))
	file := newRenderedFile(gitignoreFile, []byte(content), WriteModeMerge, KindGitignore)
	file.Reference = g.referenceSections()
	return []RenderedFile{file}, nil
}

// referenceSections returns the PRISTINE managed block: every entry golem
// requires, rendered from requiredGitignoreEntries alone and never from the file
// on disk. It is the reference drift detection diffs against — see
// managed_reference.go for why the merge result cannot be one.
func (g *GitignoreGenerator) referenceSections() []ManagedSection {
	return []ManagedSection{{
		Name:    gitignoreSectionName,
		Version: markerVersion(g.ctx),
		Content: joinBlockLines(requiredGitignoreEntries),
	}}
}

// readGitignore returns the current contents of the .gitignore at path, or an
// empty string when the file does not exist.
func readGitignore(path string) (string, error) {
	exists, err := PathExists(path)
	if err != nil || !exists {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// renderGitignoreContent computes the merged .gitignore content for an existing
// file body. Every required entry that is absent from the file is folded into
// the single golem:generated block, which is created when the file has none.
// It returns the full merged content and the entries that were added; when the
// merge is a no-op the returned content is byte-identical to existing, which is
// how callers detect "nothing to do".
//
// The managed region is rendered as ONE block holding the full union (see
// managed_block.go). Appending a second block of the same name — the older
// behaviour — broke the section-level invariant that drift detection and
// mandatory/suggested apply both rely on, so a subsequent
// `gol update workspace` destroyed the managed entries and never converged.
func renderGitignoreContent(existing, version string) (content string, toAdd []string) {
	for _, entry := range requiredGitignoreEntries {
		if !containsLine(existing, entry) {
			toAdd = append(toAdd, entry)
		}
	}
	return upsertManagedBlock(existing, MarkerStyleHash, gitignoreSectionName, version, toAdd), toAdd
}

// containsLine checks if the text contains the given line (ignoring trailing whitespace).
func containsLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == strings.TrimSpace(line) {
			return true
		}
	}
	return false
}
