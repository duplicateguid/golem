//go:build integration && linux

package docsagreement

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"udit.ca/golem/cmd"
	"udit.ca/golem/tests/harness"
)

// A command in a code block is something a reader types. These guards hold
// every such command, and its flags, to the command tree, and hold the list on
// the Command Map to the same tree.

const (
	docsContentDir = "docs/content"
	readmeFile     = "README.md"
	commandMapPage = "docs/content/docs/cli-reference/command-map.md"
	listHeading    = "## All Commands"
	cliName        = "gol"
	helpCommand    = "help"
)

// pluginCommands are the command paths that come from a plugin, so the tree
// does not hold them. The last four are made-up plugins the authoring pages use
// as examples. A command under one of these paths is not checked.
var pluginCommands = []string{
	"cluster", "report", "semver", "stats", "plugin-manager", "tools",
	"hello", "my-plugin", "validate my-plugin", "validate repo-lint",
}

// Code block languages, by how their lines are read.
var (
	shellLanguages   = []string{"bash", "sh", "shell", "powershell"}
	ignoredLanguages = []string{"go", "json", "markdown", "mermaid"}
)

const (
	languageConsole = "console"
	languageYAML    = "yaml"
	promptPrefix    = "$ "
)

// golWord is how a command line names the CLI.
const golWord = `(?:"\$\{[A-Z_]+:-gol\}"|\$\{[A-Z_]+:-gol\}|gol)(?:\s+|$)`

var (
	// In a shell line, a command starts the line or follows an operator.
	shellCall = regexp.MustCompile(`(?:^|[;&|(])\s*(?:(?:sudo|[A-Z_][A-Z0-9_]*=\S*)\s+)*` + golWord)
	// In YAML it may also be a list item or a value, and may be quoted.
	yamlCall = regexp.MustCompile(`(?:^\s*(?:-\s+)?|:\s+|&&\s*)['"]*` + golWord)
	// In printed output, golem names a command after an arrow or a label.
	outputCall = regexp.MustCompile(`(?:^\s*|→\s*|:\s+|Retry\s+)` + golWord)
	// In any block, a command may be quoted with backticks.
	quotedCall = regexp.MustCompile("`" + golWord + "([^`]*)`")

	fence = regexp.MustCompile("^\\s*(?:>\\s*)?(`{3,}|~{3,})\\s*([A-Za-z0-9_-]*)")
)

// docCommand is one command a page shows: the words after "gol".
type docCommand struct {
	file string
	line int
	args []string
}

// codeLine is one line of a code block, with any continuation lines joined.
type codeLine struct {
	number         int
	language, text string
}

// codeLines returns the lines of a Markdown page's fenced code blocks.
func codeLines(page string) []codeLine {
	var (
		lines            []codeLine
		open, language   string
		pending          string
		pendingStartLine int
	)
	for i, text := range strings.Split(page, "\n") {
		m := fence.FindStringSubmatch(text)
		switch {
		case open == "":
			if m != nil {
				open, language, pending = m[1], m[2], ""
			}
		case m != nil && m[2] == "" && strings.HasPrefix(m[1], open):
			open = ""
		default:
			if pending == "" {
				pendingStartLine = i + 1
			}
			if head, continued := strings.CutSuffix(text, `\`); continued {
				pending += head + " "
				continue
			}
			lines = append(lines, codeLine{pendingStartLine, language, pending + text})
			pending = ""
		}
	}
	return lines
}

// lineCommands returns the words after "gol" of each command on a code line.
func lineCommands(line codeLine) [][]string {
	if slices.Contains(ignoredLanguages, line.language) {
		return nil
	}
	var found [][]string
	for _, m := range quotedCall.FindAllStringSubmatch(line.text, -1) {
		found = append(found, words(m[1]))
	}
	text := quotedCall.ReplaceAllString(line.text, "")
	call := outputCall
	switch prompt, hasPrompt := strings.CutPrefix(strings.TrimSpace(text), promptPrefix); {
	case hasPrompt: // a transcript, whatever the block's language
		text, call = withoutComment(prompt), shellCall
	case slices.Contains(shellLanguages, line.language):
		text, call = withoutComment(text), shellCall
	case line.language == languageYAML:
		text, call = withoutComment(text), yamlCall
	case line.language == languageConsole:
		return found
	}
	for _, at := range call.FindAllStringIndex(text, -1) {
		found = append(found, words(text[at[1]:]))
	}
	return found
}

// withoutComment cuts a "#" comment that is not inside quotes.
func withoutComment(text string) string {
	var quote rune
	previous := ' '
	for i, r := range text {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#' && (previous == ' ' || previous == '\t'):
			return text[:i]
		}
		previous = r
	}
	return text
}

// words splits the rest of a command line, up to where the shell would end the
// command, or a comma ends it in a sentence. The brackets of a synopsis such as
// "[--force]" are dropped.
func words(rest string) []string {
	var found []string
	for _, word := range strings.Fields(rest) {
		if strings.ContainsAny(word[:1], "|&;>#(") || strings.HasPrefix(word, "2>") {
			break
		}
		end := strings.IndexAny(word, `;),`)
		if end >= 0 {
			word = word[:end]
		}
		if word = strings.Trim(word, `[]"',.:`); word != "" {
			found = append(found, word)
		}
		if end >= 0 {
			break
		}
	}
	return found
}

// commandsIn returns the commands of every code block in the docs and the README.
func commandsIn(fsys fs.FS) ([]docCommand, error) {
	files := []string{readmeFile}
	err := fs.WalkDir(fsys, docsContentDir, func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && path.Ext(name) == ".md" {
			files = append(files, name)
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", docsContentDir, err)
	}
	var commands []docCommand
	for _, name := range files {
		page, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
		for _, line := range codeLines(string(page)) {
			for _, args := range lineCommands(line) {
				commands = append(commands, docCommand{name, line.number, args})
			}
		}
	}
	return commands, nil
}

// commandProblem says what the tree does not have of a command, or "".
func commandProblem(root *cobra.Command, args []string) string {
	current := root
	var path []string
	positional := false // once set, a word no longer selects a command
	for i := 0; i < len(args); i++ {
		word := args[i]
		if word == "--" {
			return ""
		}
		if strings.HasPrefix(word, "-") && len(word) > 1 {
			takesNext, known := lookUpFlag(current, word)
			if !known && !current.DisableFlagParsing {
				return fmt.Sprintf("%q has no flag %s", current.CommandPath(), word)
			}
			if takesNext {
				i++
			}
			continue
		}
		path = append(path, word)
		if slices.Contains(pluginCommands, strings.Join(path, " ")) {
			return ""
		}
		if positional || !current.HasSubCommands() {
			continue
		}
		if isPlaceholder(word) {
			positional = true
			continue
		}
		next := subcommand(current, word)
		if next == nil {
			return fmt.Sprintf("%q has no command %q", current.CommandPath(), word)
		}
		current = next
	}
	return ""
}

// isPlaceholder reports a word that stands for one the reader chooses.
func isPlaceholder(word string) bool {
	return strings.ContainsAny(word, "<>{}$") || word == "command" || word == "subcommand" || word == "flags"
}

// subcommand returns the command that name, or an alias, selects under parent.
func subcommand(parent *cobra.Command, name string) *cobra.Command {
	if name == helpCommand {
		return parent
	}
	for _, child := range parent.Commands() {
		if child.Name() == name || child.HasAlias(name) {
			return child
		}
	}
	return nil
}

// lookUpFlag reports whether command has the flag a word names, and whether the
// flag takes the following word as its value.
func lookUpFlag(command *cobra.Command, word string) (takesNext, known bool) {
	// Cobra adds these only when it runs.
	if word == "--help" || word == "-h" || (word == "--version" && !command.HasParent()) {
		return false, true
	}
	_ = command.InheritedFlags() // merges the parents' persistent flags
	name, long := strings.CutPrefix(word, "--")
	if long {
		name, _, hasValue := strings.Cut(name, "=")
		flag := command.Flag(name)
		return flag != nil && !hasValue && takesValue(flag), flag != nil
	}
	letters, _, hasValue := strings.Cut(word[1:], "=")
	for i := range letters {
		flag := command.Flags().ShorthandLookup(letters[i : i+1])
		if flag == nil {
			return false, false
		}
		if takesValue(flag) {
			return !hasValue && i == len(letters)-1, true
		}
	}
	return false, true
}

func takesValue(flag *pflag.Flag) bool { return flag.NoOptDefVal == "" }

// unknownCommandProblems reports each command of a page that the tree does not have.
func unknownCommandProblems(root *cobra.Command, commands []docCommand) []string {
	var problems []string
	for _, c := range commands {
		if problem := commandProblem(root, c.args); problem != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: %s %s: %s",
				c.file, c.line, cliName, strings.Join(c.args, " "), problem))
		}
	}
	return problems
}

// commandPaths returns the path of every command a user can run under parent.
func commandPaths(parent *cobra.Command) []string {
	var paths []string
	for _, child := range parent.Commands() {
		if child.Hidden || child.Name() == helpCommand {
			continue
		}
		paths = append(paths, child.CommandPath())
		paths = append(paths, commandPaths(child)...)
	}
	return paths
}

var listRow = regexp.MustCompile("^\\| `([^`]+)` \\|")

// listedCommands returns the commands that have a row under the list heading.
func listedCommands(page string) []string {
	_, section, _ := strings.Cut(page, listHeading+"\n")
	section, _, _ = strings.Cut(section, "\n## ")
	var listed []string
	for _, line := range strings.Split(section, "\n") {
		if m := listRow.FindStringSubmatch(line); m != nil {
			listed = append(listed, m[1])
		}
	}
	return listed
}

// commandListProblems reports each command without a row, and each row without
// a command.
func commandListProblems(root *cobra.Command, page string) []string {
	listed, paths := listedCommands(page), commandPaths(root)
	var problems []string
	for _, p := range paths {
		if !slices.Contains(listed, p) {
			problems = append(problems, fmt.Sprintf("%s does not list `%s` under %q", commandMapPage, p, listHeading))
		}
	}
	for _, name := range listed {
		if !slices.Contains(paths, name) {
			problems = append(problems, fmt.Sprintf("%s lists `%s`, which %s does not have", commandMapPage, name, cliName))
		}
	}
	return problems
}

func TestDocsCommandsExist(t *testing.T) {
	commands, err := commandsIn(os.DirFS(harness.RepoRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) == 0 {
		t.Fatal("no commands found in the docs: the extraction is broken")
	}
	for _, problem := range unknownCommandProblems(cmd.Root(), commands) {
		t.Error(problem)
	}
}

func TestCommandMapListsEveryCommand(t *testing.T) {
	page, err := fs.ReadFile(os.DirFS(harness.RepoRoot(t)), commandMapPage)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range commandListProblems(cmd.Root(), string(page)) {
		t.Error(problem)
	}
}

// fakeTree is a small command tree, so the cases below do not move with gol's.
func fakeTree() *cobra.Command {
	run := func(*cobra.Command, []string) {}
	root := &cobra.Command{Use: cliName}
	root.PersistentFlags().BoolP("verbose", "v", false, "")
	root.PersistentFlags().String("config", "", "")
	build := &cobra.Command{Use: "build", Aliases: []string{"b"}, Run: run}
	images := &cobra.Command{Use: "images [name]", Run: run}
	images.Flags().StringP("namespace", "n", "", "")
	build.AddCommand(images)
	pass := &cobra.Command{Use: "repo-version", Run: run, DisableFlagParsing: true}
	hidden := &cobra.Command{Use: "secret", Hidden: true, Run: run}
	root.AddCommand(build, pass, hidden)
	return root
}

// The guards above pass on a healthy tree, which says nothing about whether
// they can fail. These run them over pages that are each broken in one way.
func TestDocsCommandGuardReportsDrift(t *testing.T) {
	tests := []struct {
		name, language, block string
		want                  string // "" means no problem
	}{
		{"known command and flags", "bash", "gol -v build images api -n ns --config=x --help", ""},
		{"alias, global value flag and root version", "sh", "gol --config /d b images\ngol --version\ngol help build", ""},
		{"unknown command", "bash", "gol rebuild", `"gol" has no command "rebuild"`},
		{"unknown subcommand", "bash", "gol build imagez", `"gol build" has no command "imagez"`},
		{"unknown flag", "bash", "gol build images --force", `has no flag --force`},
		{"unknown shorthand", "bash", "gol build images -vz", `has no flag -vz`},
		{"after an operator and assignment", "bash", "cd x && A=1 sudo gol nope", `no command "nope"`},
		{"continued line", "bash", "gol build images \\\n  --force", `has no flag --force`},
		{"synopsis brackets", "bash", "gol build [command] [--force]", `has no flag --force`},
		{"comment", "bash", "ls # gol nope", ""},
		{"synopsis placeholders", "bash", "gol build [command] [flags]", ""},
		{"synopsis flags only", "bash", "gol build [flags]", ""},
		{"ends at a comma", "text", "gol build, latest 40", ""},
		{"ends at a pipe", "bash", "gol build | grep --force", ""},
		{"ends after --", "bash", "gol build images -- --force", ""},
		{"passthrough flags", "bash", "gol repo-version --json", ""},
		{"plugin commands", "bash", "gol cluster switch x --y\ngol build my-plugin", `no command "my-plugin"`},
		{"skipped plugin path", "bash", "gol cluster show --json\ngol tools install", ""},
		{"console prompt", languageConsole, "$ gol nope", `no command "nope"`},
		{"prompt in a shell block", "bash", "$ gol nope", `no command "nope"`},
		{"console output is not a command", languageConsole, "$ ls\ngol nope", ""},
		{"quoted in output", languageConsole, "Run `gol nope` first", `no command "nope"`},
		{"suggested after an arrow", "text", "  → gol nope", `no command "nope"`},
		{"suggested after a label", "", "Retry  gol nope", `no command "nope"`},
		{"prose in output", "text", "what gol knows about it", ""},
		{"yaml step", languageYAML, "  - cmd: gol nope", `no command "nope"`},
		{"yaml binary variable", languageYAML, `- '"${BIN:-gol}" nope'`, `no command "nope"`},
		{"yaml prose", languageYAML, "desc: \"built via gol nope\"", ""},
		{"ignored language", "go", "gol nope", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := "Run `gol prose` here.\n```" + tc.language + "\n" + tc.block + "\n```\n"
			commands, err := commandsIn(fstest.MapFS{
				readmeFile:                  &fstest.MapFile{},
				docsContentDir + "/page.md": &fstest.MapFile{Data: []byte(page)},
			})
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(unknownCommandProblems(fakeTree(), commands), "\n")
			if tc.want == "" && got != "" {
				t.Fatalf("unexpected problems:\n%s", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("problems = %q, want one containing %q", got, tc.want)
			}
		})
	}
}

func TestCommandListGuardReportsDrift(t *testing.T) {
	const healthy = listHeading + "\n\n| `gol build` | x |\n| `gol build images` | x |\n" +
		"| `gol repo-version` | x |\n\n## Next\n| `gol gone` | x |\n"
	tests := []struct {
		name, page string
		want       string
	}{
		{"healthy", healthy, ""},
		{"missing row", strings.Replace(healthy, "| `gol build images` | x |\n", "", 1), "does not list `gol build images`"},
		{"stale row", strings.Replace(healthy, "| `gol build` |", "| `gol old` | x |\n| `gol build` |", 1), "lists `gol old`"},
		{"no heading", "| `gol build` | x |\n", "does not list `gol build`"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(commandListProblems(fakeTree(), tc.page), "\n")
			if tc.want == "" && got != "" {
				t.Fatalf("unexpected problems:\n%s", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("problems = %q, want one containing %q", got, tc.want)
			}
		})
	}
}
