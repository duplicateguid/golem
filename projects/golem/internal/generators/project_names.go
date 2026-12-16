package generators

import (
	"fmt"
	"strings"
	"unicode"
)

// This file owns the single definition of a representable project directory
// name — the name golem turns into a `build-<name>` task, a
// `golem:generated build-<name>` section marker, a `PROJECT_NAME` YAML scalar
// and a `gol build <lang> <name>` shell argument.
//
// It exists because golem derived that name three separate ways and the three
// were not inverses of each other:
//
//  1. wrapTaskfileSections EMITS `# golem:generated build-<name> <version>`
//  2. classifyLine READS the marker by tokenising on WHITESPACE
//  3. managedTaskKeyLine READS the task key by splitting at the FIRST COLON
//
// A name containing a space satisfies (1), is truncated by (2), and produces an
// `eject task` listing that offers a task which does not exist — ejecting it
// then fabricates a duplicate. A name containing a colon is truncated by (3), so
// the task is emitted with no markers at all and is silently absent from the
// managed set: invisible to drift, un-ejectable, never updated.
//
// The remedy is to REJECT a name that cannot round-trip, rather than to widen
// the marker grammar to carry it. Quoting names inside markers would change the
// on-disk format that every already-generated repository carries, turning a
// wording defect into a migration. The set of legal project names is in any case
// already implicitly constrained by everything downstream that interpolates the
// name into a shell command.
//
// Rejection rather than normalisation is also what keeps this safe. A validator
// that SANITISED `my api` to `my-api` would silently map two distinct project
// directories onto one task name whenever `my-api` also existed — replacing a
// visibly broken task with an invisibly shadowed one, which is strictly worse.

// projectNameExtraRunes are the non-alphanumeric runes permitted inside a
// project name. Everything outside this set plus Unicode letters and digits is
// refused, because an ALLOW-list is the only form of this check that stays
// correct as the downstream grammars (YAML keys, marker tokenisation, shell
// words) accumulate new metacharacters.
const projectNameExtraRunes = "-_."

// ValidateProjectName reports whether name can be used as a golem project
// directory name, returning an error that names the offending directory and the
// specific rune that makes it unrepresentable.
//
// Unicode letters are deliberately allowed: `café-service` round-trips through
// every derivation correctly, so
// restricting to ASCII would reject a name that has never been broken.
func ValidateProjectName(name string) error {
	if name == "" {
		return fmt.Errorf("project directory %q: a project name cannot be empty", name)
	}
	if name == "." || name == ".." {
		return fmt.Errorf("project directory %q: reserved directory name", name)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf(
			"project directory %q: a leading hyphen makes the name indistinguishable from a flag "+
				"when passed to `gol build`; rename the directory", name)
	}
	if err := checkProjectNameRunes(name); err != nil {
		return err
	}
	if !hasLetterOrDigit(name) {
		return fmt.Errorf(
			"project directory %q: a project name must contain at least one letter or digit", name)
	}
	return nil
}

// checkProjectNameRunes returns an error for the first rune of name that falls
// outside the allowed set, explaining what it would break.
func checkProjectNameRunes(name string) error {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(projectNameExtraRunes, r) {
			continue
		}
		what := describeProjectNameRune(r)
		return fmt.Errorf(
			"project directory %q: %s cannot appear in a project name — golem derives the "+
				"`build-%s` task name, its `golem:generated` marker and a shell argument from it, "+
				"and %s does not survive all three; rename the directory using letters, digits, "+
				"hyphen, underscore or dot",
			name, what, name, what)
	}
	return nil
}

// describeProjectNameRune renders a rune for an error message, naming the
// whitespace characters that would otherwise be invisible in the output.
func describeProjectNameRune(r rune) string {
	switch r {
	case ' ':
		return "a space"
	case '\t':
		return "a tab"
	case '\n':
		return "a newline"
	case '\r':
		return "a carriage return"
	case ':':
		return "a colon"
	default:
		return fmt.Sprintf("%q", r)
	}
}

// hasLetterOrDigit reports whether name carries at least one letter or digit, so
// a name made only of separators (".", "---") is refused.
func hasLetterOrDigit(name string) bool {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// validateProjectNames checks every detected project name, returning the first
// failure.
//
// It is called from RenderPlan, which is the single path `gol generate`,
// `gol eject` (via cmd/eject planFn), drift detection and
// `gol update workspace` all render through. Validating there — rather than
// in each enumeration — is what stops generators' listSubdirs and
// internal/eject's ProjectDirs from ever disagreeing about which projects are
// legal.
func validateProjectNames(names []string) error {
	for _, name := range names {
		if err := ValidateProjectName(name); err != nil {
			return err
		}
	}
	return nil
}
