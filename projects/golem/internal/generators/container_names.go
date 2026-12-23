package generators

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// This file owns the single definition of the `stage-artifacts-<container>`
// task name and of a representable container directory name. It is the
// container-side counterpart of project_names.go, and follows the same rule for
// the same reason: REJECT a name that cannot round-trip, never sanitise it.
//
// Two defects motivate it:
//
//   - a container directory name is interpolated into the task key and
//     its `golem:generated` markers exactly as a project name is, so it breaks
//     the same way project names did. `images/my runner` emitted markers that
//     classifyLine read back as `stage-artifacts-my` (eject offered a task that
//     does not exist), and `images/a:b` emitted a task with no markers at
//     all (invisible to drift and eject).
//   - the name was derived at four independent sites by flattening `/`
//     to `-`, which is not injective. `images/a/b` and `images/a-b`
//     both became `stage-artifacts-a-b`, producing a duplicate YAML key whose
//     second occurrence task(1) silently discards.
//
// Nested layouts such as `base/secure/go` are supported, so `/` is legal and the
// flattening is kept: every existing repository keeps its task names. What
// changes is that a flattening that would merge two containers is refused with
// an error naming both, instead of silently unstaging one of them.

// StageArtifactsTaskName returns the name of the task that stages artifacts
// into a container's build context. Every site that names this task — the
// taskfile generator, its fan-out parent, eject, and `gol build|deploy
// images <name>` — must call it, so the derivations cannot diverge.
func StageArtifactsTaskName(container string) string {
	return "stage-artifacts-" + strings.ReplaceAll(container, "/", "-")
}

// ValidateContainerName reports whether name, a container directory path
// relative to images/ with `/` separators, can be carried by the
// `stage-artifacts-<container>` task key and its section markers. Each
// `/`-separated segment must follow the project-name grammar: letters, digits,
// `-`, `_` and `.`, with at least one letter or digit.
func ValidateContainerName(name string) error {
	if name == "" {
		return fmt.Errorf("container directory %q: a container name cannot be empty", name)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf(
			"container directory %q: a leading hyphen makes the name indistinguishable from a flag "+
				"when passed to `gol build images`; rename the directory", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if err := checkContainerSegment(name, segment); err != nil {
			return err
		}
	}
	return nil
}

// checkContainerSegment validates one `/`-separated segment of the container
// directory name, reporting the whole name so the directory is identifiable.
func checkContainerSegment(name, segment string) error {
	if segment == "" || segment == "." || segment == ".." {
		return fmt.Errorf("container directory %q: empty or reserved path segment %q", name, segment)
	}
	for _, r := range segment {
		if isProjectNameRune(r) {
			continue
		}
		what := describeProjectNameRune(r)
		return fmt.Errorf(
			"container directory %q: %s cannot appear in a container name — golem derives the "+
				"`%s` task name and its `golem:generated` marker from it, and %s does not "+
				"survive both; rename the directory using letters, digits, hyphen, underscore or dot",
			name, what, StageArtifactsTaskName(name), what)
	}
	if !hasLetterOrDigit(segment) {
		return fmt.Errorf(
			"container directory %q: path segment %q must contain at least one letter or digit", name, segment)
	}
	return nil
}

// validateContainerNames checks every container name and then that no two of
// them derive the same stage-artifacts task name, returning the first failure.
// Duplicate entries are the same directory and are not a collision.
//
// It is called from RenderPlan next to validateProjectNames, so generate,
// eject, drift detection and update workspace all refuse the same repositories.
func validateContainerNames(names []string) error {
	unique := uniqueSorted(names)
	for _, name := range unique {
		if err := ValidateContainerName(name); err != nil {
			return err
		}
	}
	owner := make(map[string]string, len(unique))
	for _, name := range unique {
		task := StageArtifactsTaskName(name)
		if other, taken := owner[task]; taken {
			return fmt.Errorf(
				"container directories %q and %q both derive the task name %q — golem flattens `/` "+
					"to `-` in container names, so one of them would never be staged; rename one of "+
					"the directories", other, name, task)
		}
		owner[task] = name
	}
	return nil
}

// ValidateContainerDirs applies validateContainerNames to the container
// directories detected under the images directory of root, using the same enumeration as
// `gol generate` (listContainerDirs, which includes nested Dockerfile
// directories). internal/eject calls it so that eject refuses the repositories
// RenderPlan refuses, even though its own listing sees only immediate
// sub-directories.
func ValidateContainerDirs(root string) error {
	return validateContainerNames(listContainerDirs(filepath.Join(root, layout.For(root).Images)))
}

// renderedContainerNames returns every container name the plan may turn into a
// stage-artifacts task: the detected directories plus the artifact mapping's
// keys, which drive task emission independently of detection.
func renderedContainerNames(ctx *WizardContext) []string {
	names := append([]string(nil), ctx.Containers...)
	for container := range ctx.Mapping {
		names = append(names, container)
	}
	return names
}

// isProjectNameRune reports whether r belongs to the project-name grammar
// (project_names.go), which each container path segment also follows.
func isProjectNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(projectNameExtraRunes, r)
}

func uniqueSorted(names []string) []string {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
