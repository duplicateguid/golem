//go:build integration && linux

package docsagreement

// removed-vocabulary:allow-file — this guard has to name what it forbids.

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// internal/generators/removed_vocabulary_test.go sweeps the RENDERED output of
// every generator for commands Golem removed. That scope is deliberate, but it
// leaves hand-written text unguarded: Go comments, docs pages, Dockerfiles and
// workflows that no generator renders. That is the most ordinary way removed
// vocabulary re-enters the tree. A comment arrives whole in a merge, so there is
// no conflict for a reviewer to read and nothing for the generator sweep to see.
//
// This is the second population: every text file in the repository. The two
// sweeps are kept separate because their exclusions differ. Generated output
// may never name a removed command. Hand-written text sometimes has to, for
// migration notes, historical ADRs, read-only backward-compatibility anchors,
// and the guards themselves.
//
// Those legitimate uses opt out IN PLACE, with a marker, rather than through a
// path list here, because they are scattered and a path list would drift. A
// marker only counts when it begins a comment (`//`, `#` or `<!--`), so prose
// that merely mentions a marker, like the docs describing this guard, does not
// exempt itself:
//
//   - removedVocabAllowFile anywhere in a file exempts the whole file. Use it
//     for records that are about the removal: migration guides, ADRs, frozen
//     legacy fixtures, and guard tests.
//   - removedVocabAllowLine exempts the paragraph it opens: its own line and
//     every following line up to the next blank line. A line holding nothing
//     but comment leaders (`//`, `#`, `>`) counts as blank. In Markdown, put it
//     in an HTML comment on its own line directly above the paragraph, or
//     inline mid-paragraph.
//
// A marker that exempts nothing fails the sweep as well, so the allow-list
// cannot quietly outlive the text it was written for.
//
// The sweep reads the working tree, not the git index. The build container has
// no usable .git, so untracked files in a local checkout are scanned too.
//
// It lives in the docsagreement package, not the integration package, so that
// docs-link-check.yml runs it on docs-only and root *.md pull requests, which
// ci.yaml ignores. In the integration package it never ran on the edits most
// likely to reintroduce a removed command: a docs page or the README.

const (
	removedVocabAllowFile = "removed-vocabulary:allow-file"
	removedVocabAllowLine = "removed-vocabulary:allow"

	// removedVocabScopeFile and removedVocabScopeLine are the scopes
	// allowMarkerRe captures.
	removedVocabScopeFile = "allow-file"
	removedVocabScopeLine = "allow"

	// removedVocabMaxFileBytes skips files too large to be hand-written text.
	removedVocabMaxFileBytes = 4 << 20
	// removedVocabBinaryProbe is how many leading bytes are checked for a NUL
	// to tell a binary from text, the same heuristic git uses.
	removedVocabBinaryProbe = 8000
	// removedVocabMinFiles is the population floor. The tree holds well over a
	// thousand tracked text files; a sweep that reaches far fewer has stopped
	// walking the repository, and its clean verdict would mean nothing.
	removedVocabMinFiles = 800
)

// removedCommandRe matches a removed golem command, case-insensitively, spelled
// with the binary name or the product name. Case matters here as it does in the
// generator sweep: the legacy merge banner spells it "Golem Init Merge". The trailing word boundary keeps ordinary
// prose such as "golem initialises" from matching.
//
// Only removed COMMANDS are swept. The removed inline `--eject` flag is still
// named by around twenty deliberate migration notes, and the generator sweep
// already stops it reaching emitted text.
var removedCommandRe = regexp.MustCompile(`(?i)\bgol(?:em)?\s+init\b`)

// splitCommandHeadRe and splitCommandTailRe catch the command wrapped across a
// line break: a line ending in "gol" followed by a line that, once comment
// and quote leaders are stripped, starts with "init". Wrapped comments and
// Markdown prose split it this way routinely.
var (
	splitCommandHeadRe = regexp.MustCompile("(?i)\\bgol(?:em)?[\\s`]*$")
	splitCommandTailRe = regexp.MustCompile(`(?i)^[\s/#>*]*init\b`)
)

// namesRemovedCommand reports whether lines[i] names a removed command, either
// whole or wrapped onto lines[i+1].
func namesRemovedCommand(lines []string, i int) bool {
	if removedCommandRe.MatchString(lines[i]) {
		return true
	}
	return i+1 < len(lines) && splitCommandHeadRe.MatchString(lines[i]) && splitCommandTailRe.MatchString(lines[i+1])
}

// allowMarkerRe matches an allow marker that begins a comment and captures its
// scope. allow-file is listed first so it is not read as allow.
var allowMarkerRe = regexp.MustCompile(`(?://|#|<!--)\s*removed-vocabulary:(allow-file|allow)\b`)

// allowMarkerScope returns the scope of the allow marker on line, or "" when
// the line carries none.
func allowMarkerScope(line string) string {
	m := allowMarkerRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return m[1]
}

// removedVocabSkipDirNames are directory names never descended into: VCS data,
// dependencies, build output, and the local tool and editor state that
// .gitignore excludes. Hidden directories are NOT skipped wholesale, so a
// tracked source directory such as .devcontainer/ is still swept.
var removedVocabSkipDirNames = map[string]bool{
	".git":         true,
	".task":        true,
	".idea":        true,
	".vscode":      true,
	".vs":          true,
	".squad":       true,
	".copilot":     true,
	"node_modules": true,
	"vendor":       true,
	"artifacts":    true,
	"logs":         true,
}

// removedVocabSkipDirPaths are repository-relative directories that hold
// generated or locally-installed content rather than source.
var removedVocabSkipDirPaths = map[string]bool{
	"docs/public":    true,
	"docs/resources": true,
	".github/agents": true,
	// Git worktrees checked out by local agent sessions: other commits of this
	// repository, not part of the tree under test.
	".claude/worktrees": true,
}

// removedVocabSentinels are files the sweep must reach. Between them they cover
// every population that were once found unguarded: Go source, docs pages,
// Dockerfiles, workflows and the root taskfile.
var removedVocabSentinels = []string{
	"README.md",
	"taskfile.yml",
	".github/workflows/ci.yaml",
	"containers/golem-runner/Dockerfile",
	"docs/content/docs/_index.md",
	"projects/golem/cmd/root.go",
}

// removedVocabFinding is a single line naming a removed command.
type removedVocabFinding struct {
	line int
	text string
}

// removedVocabScan is the result of scanning one file.
type removedVocabScan struct {
	findings []removedVocabFinding
	// staleMarkers holds the 1-based lines of allow markers that exempt nothing.
	staleMarkers []int
}

// scanRemovedVocabulary reports every line of content that names a removed
// command without an allow marker, and every allow marker that covers none.
func scanRemovedVocabulary(content string) removedVocabScan {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if allowMarkerScope(line) == removedVocabScopeFile {
			return scanAllowedFile(lines, i+1)
		}
	}

	var res removedVocabScan
	scope := newAllowScope()
	for i, line := range lines {
		if isParagraphBreak(line) {
			scope.close(&res)
			continue
		}
		if allowMarkerScope(line) == removedVocabScopeLine {
			scope.close(&res)
			scope.open(i + 1)
		}
		if !namesRemovedCommand(lines, i) {
			continue
		}
		if scope.cover() {
			continue
		}
		res.findings = append(res.findings, removedVocabFinding{line: i + 1, text: strings.TrimSpace(line)})
	}
	scope.close(&res)
	return res
}

// scanAllowedFile handles a file carrying the file-scope marker: nothing in it
// is a finding, but the marker is stale unless the file names a removed command.
func scanAllowedFile(lines []string, markerLine int) removedVocabScan {
	for i := range lines {
		if namesRemovedCommand(lines, i) {
			return removedVocabScan{}
		}
	}
	return removedVocabScan{staleMarkers: []int{markerLine}}
}

// allowScope tracks the paragraph opened by a line-scope marker.
type allowScope struct {
	start int // 1-based marker line; 0 when no scope is open
	used  bool
}

func newAllowScope() *allowScope { return &allowScope{} }

func (s *allowScope) open(line int) { s.start, s.used = line, false }

// cover reports whether an open scope exempts the current line, and records
// that the scope was needed.
func (s *allowScope) cover() bool {
	if s.start == 0 {
		return false
	}
	s.used = true
	return true
}

// close ends the open scope, recording its marker as stale if it exempted
// nothing.
func (s *allowScope) close(res *removedVocabScan) {
	if s.start != 0 && !s.used {
		res.staleMarkers = append(res.staleMarkers, s.start)
	}
	s.start, s.used = 0, false
}

// isParagraphBreak reports whether line ends a paragraph: it is empty, or holds
// only comment or quote leaders, as a `//` line inside a Go doc comment does.
func isParagraphBreak(line string) bool {
	return strings.Trim(line, " \t\r/#>") == ""
}

// skipRemovedVocabDir reports whether the sweep should not descend into the
// directory at rel, whose base name is name.
func skipRemovedVocabDir(rel, name string) bool {
	if rel == "." {
		return false
	}
	return removedVocabSkipDirNames[name] || removedVocabSkipDirPaths[rel]
}

// readSweepableText returns the content of path, or ok=false for a file that
// is not hand-written text: too large, or binary.
func readSweepableText(t *testing.T, path string, size int64) (string, bool) {
	t.Helper()
	if size > removedVocabMaxFileBytes {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if bytes.IndexByte(data[:min(len(data), removedVocabBinaryProbe)], 0) >= 0 {
		return "", false
	}
	return string(data), true
}

// collectRemovedVocabTexts walks root and returns the text of every sweepable
// file, keyed by slash-separated repository-relative path.
func collectRemovedVocabTexts(t *testing.T, root string) map[string]string {
	t.Helper()

	texts := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipRemovedVocabDir(rel, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if content, ok := readSweepableText(t, path, info.Size()); ok {
			texts[rel] = content
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return texts
}

// TestNoHandWrittenSourceNamesARemovedCommand sweeps every text file in the
// repository for a removed command outside an allow marker.
//
// The population is asserted before the verdict. A sweep over zero files finds
// zero offenders and passes, which is indistinguishable from a clean tree.
func TestNoHandWrittenSourceNamesARemovedCommand(t *testing.T) {
	root := harness.RepoRoot(t)
	texts := collectRemovedVocabTexts(t, root)

	if len(texts) < removedVocabMinFiles {
		t.Fatalf("swept %d files under %s, want at least %d; the sweep did not reach the "+
			"repository, so a zero-offender result would be meaningless", len(texts), root, removedVocabMinFiles)
	}
	for _, sentinel := range removedVocabSentinels {
		if _, ok := texts[sentinel]; !ok {
			t.Errorf("sweep never read %s; a population it is meant to guard is not being scanned", sentinel)
		}
	}

	for rel, content := range texts {
		res := scanRemovedVocabulary(content)
		for _, f := range res.findings {
			t.Errorf("%s:%d names a removed command: %s\n  Rewrite it, or if the reference is a deliberate "+
				"migration or historical note, mark it with %q (paragraph) or %q (file).",
				rel, f.line, f.text, removedVocabAllowLine, removedVocabAllowFile)
		}
		for _, line := range res.staleMarkers {
			t.Errorf("%s:%d carries a removed-vocabulary allow marker that exempts nothing; remove it", rel, line)
		}
	}
}

// TestRemovedVocabularySourceScanCanDetect is the positive control for the
// scanner. The tree-wide sweep reports "clean" both when the tree is clean and
// when the scanner has stopped matching, so the scanner is exercised against
// text whose verdict is known.
func TestRemovedVocabularySourceScanCanDetect(t *testing.T) {
	tests := []struct {
		name         string
		content      string
		wantFindings []int
		wantStale    []int
	}{
		{
			name:         "bare Go comment is a finding",
			content:      "// run `sudo gol init` first\nfunc f() {}\n",
			wantFindings: []int{1},
		},
		{
			name:         "title case banner is a finding",
			content:      "  # ─── Golem Init Merge ───\n",
			wantFindings: []int{1},
		},
		{
			name:         "word wrapped across whitespace is a finding",
			content:      "# managed by golem\tinit\n",
			wantFindings: []int{1},
		},
		{
			name:         "command wrapped across a comment line break is a finding",
			content:      "// the reset that `golem\n// init --no-sudo` performs\n",
			wantFindings: []int{1},
		},
		{
			name:         "command wrapped across a Markdown line break is a finding",
			content:      "Run golem\ninit to start.\n",
			wantFindings: []int{1},
		},
		{
			name:    "a line ending in golem followed by other text is not the command",
			content: "cd projects/golem\ninitialise the cache\n",
		},
		{
			name:    "a longer word is not the command",
			content: "golem initialises the config directory\n",
		},
		{
			name:    "marker on the same line exempts it",
			content: "It replaces `gol init --env-only`. <!-- removed-vocabulary:allow -->\n",
		},
		{
			name:    "trailing Go comment marker exempts its line",
			content: "const legacy = \"Golem Init Merge\" // removed-vocabulary:allow\n",
		},
		{
			name:         "a marker named in prose is not a marker",
			content:      "Use `removed-vocabulary:allow-file` to exempt a file.\nRun gol init.\n",
			wantFindings: []int{2},
		},
		{
			name:    "marker above exempts the whole paragraph",
			content: "<!-- removed-vocabulary:allow -->\n> `gol init` was removed.\n> Use `gol generate`, not gol init.\n",
		},
		{
			name:         "a comment-only line ends the paragraph",
			content:      "// removed-vocabulary:allow\n// `gol init` was removed.\n//\n// Run gol init.\n",
			wantFindings: []int{4},
		},
		{
			name:         "marker separated by a blank line is stale and exempts nothing",
			content:      "<!-- removed-vocabulary:allow -->\n\nRun `gol init`.\n",
			wantFindings: []int{3},
			wantStale:    []int{1},
		},
		{
			name:    "file marker exempts every line",
			content: "<!-- removed-vocabulary:allow-file -->\ngol init\n\nGolem Init Merge\n",
		},
		{
			name:      "file marker in a file naming nothing is stale",
			content:   "package x\n\n// removed-vocabulary:allow-file\n",
			wantStale: []int{3},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := scanRemovedVocabulary(tc.content)

			var gotFindings []int
			for _, f := range res.findings {
				gotFindings = append(gotFindings, f.line)
			}
			if !equalInts(gotFindings, tc.wantFindings) {
				t.Errorf("findings on lines %v, want %v", gotFindings, tc.wantFindings)
			}
			if !equalInts(res.staleMarkers, tc.wantStale) {
				t.Errorf("stale markers on lines %v, want %v", res.staleMarkers, tc.wantStale)
			}
		})
	}
}

// TestSkipRemovedVocabDir pins which directories the sweep descends into, so a
// broadened exclusion cannot silently remove a population from the guard.
func TestSkipRemovedVocabDir(t *testing.T) {
	tests := []struct {
		rel  string
		want bool
	}{
		{rel: ".", want: false},
		{rel: ".github", want: false},
		{rel: "projects/golem/tests/golden/testdata/generate-ci/.github", want: false},
		{rel: "containers", want: false},
		{rel: "docs/content", want: false},
		{rel: ".devcontainer", want: false},
		{rel: "projects/golem/.config", want: false},
		{rel: ".idea", want: true},
		{rel: ".copilot", want: true},
		{rel: ".git", want: true},
		{rel: ".task", want: true},
		{rel: "artifacts", want: true},
		{rel: "projects/golem/artifacts", want: true},
		{rel: "projects/golem/logs", want: true},
		{rel: "docs/node_modules", want: true},
		{rel: "docs/public", want: true},
		{rel: "docs/resources", want: true},
		{rel: ".github/agents", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.rel, func(t *testing.T) {
			if got := skipRemovedVocabDir(tc.rel, filepath.Base(tc.rel)); got != tc.want {
				t.Errorf("skipRemovedVocabDir(%q) = %v, want %v", tc.rel, got, tc.want)
			}
		})
	}
}

// equalInts reports whether a and b hold the same values in the same order,
// treating nil and empty as equal.
func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
