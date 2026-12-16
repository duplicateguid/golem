package eject

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// This file implements the render-plan-driven eject engine behind the native
// `gol eject workflow <name>` subcommand. A GitHub Actions workflow is
// a whole-file unit, so — unlike a taskfile step (unit.go), which is migrated or
// seeded into a managed override taskfile and wired through a flatten include —
// a workflow is ejected in place: its rendered content is written to
// .github/workflows/<name> (when it does not already exist) and stamped with the
// file-level `# golem:keep` marker (generator.go). Once the marker is present
// the file is IsOwned, so F3 generate and F5 update stop managing it — no change
// is needed there because both already honour the marker. The engine is additive
// and idempotent: re-ejecting an already-owned workflow is a no-op.

// WorkflowOptions controls ejecting one generated GitHub Actions workflow into a
// user-owned file stamped with the file-level golem:keep marker.
type WorkflowOptions struct {
	// RepoRoot is the repository root containing .github/workflows.
	RepoRoot string
	// Name is the workflow's ownership-set key: its base filename, e.g.
	// "ci.yaml" or "documentation.yaml". Used only in summary output; when
	// empty it defaults to the base name of Path.
	Name string
	// Path is the repo-relative path of the workflow, e.g.
	// ".github/workflows/ci.yaml".
	Path string
	// Content is the rendered workflow body eject writes when the file does not
	// already exist on disk. An existing file is preserved and only marked.
	Content []byte
}

// WorkflowResult records the outcome of an EjectWorkflow call so the caller can
// render a summary. Exactly one of AlreadyOwned or (Wrote/MarkerAdded) describes
// the run: an already-owned workflow is left untouched, otherwise the file is
// ensured on disk and stamped with the keep marker.
type WorkflowResult struct {
	// Name is the workflow base name that was ejected.
	Name string
	// Path is the repo-relative path of the ejected workflow.
	Path string
	// Wrote reports that the rendered content was written because the file did
	// not exist on disk (an existing file is preserved, not overwritten).
	Wrote bool
	// MarkerAdded reports that the file-level golem:keep marker was stamped.
	MarkerAdded bool
	// AlreadyOwned reports that the file already carried the keep marker, so the
	// run was an idempotent no-op.
	AlreadyOwned bool
}

// EjectWorkflow ejects a single generated workflow into a user-owned file. If
// the workflow is already owned (carries the golem:keep marker) it is a no-op.
// Otherwise the rendered content is written when the file is absent, then the
// file-level keep marker is stamped so generate/update stop managing it. It is
// additive and idempotent.
func EjectWorkflow(opts WorkflowOptions) (*WorkflowResult, error) {
	name, abs, err := resolveWorkflowTarget(opts)
	if err != nil {
		return nil, err
	}

	res := &WorkflowResult{Name: name, Path: opts.Path}
	if generators.IsOwned(generators.OwnershipTarget{
		Root: opts.RepoRoot,
		Path: opts.Path,
		Kind: generators.KindWorkflow,
	}) {
		res.AlreadyOwned = true
		return res, nil
	}

	wrote, err := ensureWorkflowFile(abs, opts.Content)
	if err != nil {
		return nil, err
	}
	res.Wrote = wrote

	added, err := generators.AddKeepMarker(abs)
	if err != nil {
		return nil, err
	}
	res.MarkerAdded = added
	return res, nil
}

// resolveWorkflowTarget validates the options and derives the workflow's display
// name and absolute on-disk path.
func resolveWorkflowTarget(opts WorkflowOptions) (name, abs string, err error) {
	if opts.RepoRoot == "" {
		return "", "", fmt.Errorf("eject workflow: repo root is required")
	}
	if opts.Path == "" {
		return "", "", fmt.Errorf("eject workflow: workflow path is required")
	}
	name = opts.Name
	if name == "" {
		name = filepath.Base(opts.Path)
	}
	return name, filepath.Join(opts.RepoRoot, opts.Path), nil
}

// ensureWorkflowFile writes the rendered content to abs when the file does not
// exist, creating its parent directory, and reports whether a write happened. An
// existing file is left untouched so user edits made before ejecting survive.
func ensureWorkflowFile(abs string, content []byte) (bool, error) {
	if _, err := os.Stat(abs); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("stat %s: %w", abs, err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return false, fmt.Errorf("creating workflow directory: %w", err)
	}
	if err := writeFileAtomic(abs, content); err != nil {
		return false, err
	}
	return true, nil
}
