package eject

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// This file implements the write engine behind `gol eject ci` (F7 / decisions
// D1a-D1b, T4). Unlike `eject workflow <name>` — which takes ownership of a
// generated workflow in place by stamping the golem:keep marker — `eject ci`
// EXPANDS the thin single-entry ci.yaml wrapper into the full inline six-job
// orchestration (the fat template) that the repo then owns outright. Because the
// thin default is already keep-marked, this is a deliberate in-place REPLACEMENT
// (the escape hatch), not an additive marker stamp: the fat content overwrites
// whatever ci.yaml is on disk, guarded by a confirmation when the existing file
// would be discarded. The fat template carries its own file-level golem:keep
// marker, so the result stays user-owned and excluded from drift.

// ciWorkflowPath is the repo-relative path of the CI workflow eject ci rewrites.
const ciWorkflowPath = ".github/workflows/ci.yaml"

// CIOptions controls expanding the thin ci.yaml into the fat inline orchestration.
type CIOptions struct {
	// RepoRoot is the repository root containing .github/workflows.
	RepoRoot string
	// Content is the rendered fat ci.yaml body eject ci writes.
	Content []byte
	// AssumeYes skips the overwrite confirmation for non-interactive use.
	AssumeYes bool
	// Confirm is invoked to authorise discarding an existing, differing ci.yaml.
	// It is only called when the on-disk file exists, differs from Content, and
	// AssumeYes is false. A nil Confirm fails closed (treated as declined).
	Confirm func() (bool, error)
}

// CIResult records the outcome of an EjectCI call so the caller can render a
// summary. Exactly one of Unchanged, Aborted or Wrote describes the run.
type CIResult struct {
	// Path is the repo-relative path of the CI workflow.
	Path string
	// Wrote reports that the fat orchestration was written (created or replaced).
	Wrote bool
	// Created reports that ci.yaml did not exist before the write.
	Created bool
	// Unchanged reports that ci.yaml already held the fat output (idempotent).
	Unchanged bool
	// Aborted reports that an existing, differing ci.yaml was preserved because
	// the overwrite was declined.
	Aborted bool
}

// EjectCI expands the thin ci.yaml wrapper into the fat inline orchestration.
// When ci.yaml is absent it is created; when it already holds the fat output the
// call is an idempotent no-op; when it exists and differs the overwrite is
// guarded by AssumeYes/Confirm and, if declined, the file is preserved. The fat
// Content carries its own golem:keep marker so the result stays user-owned.
func EjectCI(opts CIOptions) (*CIResult, error) {
	if opts.RepoRoot == "" {
		return nil, fmt.Errorf("eject ci: repo root is required")
	}
	if len(opts.Content) == 0 {
		return nil, fmt.Errorf("eject ci: rendered content is required")
	}

	abs := filepath.Join(opts.RepoRoot, filepath.FromSlash(ciWorkflowPath))
	res := &CIResult{Path: ciWorkflowPath}

	existing, err := os.ReadFile(abs)
	switch {
	case err == nil:
		if bytes.Equal(existing, opts.Content) {
			res.Unchanged = true
			return res, nil
		}
		ok, cerr := confirmCIOverwrite(opts)
		if cerr != nil {
			return nil, cerr
		}
		if !ok {
			res.Aborted = true
			return res, nil
		}
	case os.IsNotExist(err):
		res.Created = true
	default:
		return nil, fmt.Errorf("eject ci: stat %s: %w", abs, err)
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, fmt.Errorf("eject ci: creating workflow directory: %w", err)
	}
	if err := writeFileAtomic(abs, opts.Content); err != nil {
		return nil, fmt.Errorf("eject ci: %w", err)
	}
	res.Wrote = true
	return res, nil
}

// confirmCIOverwrite resolves whether an existing, differing ci.yaml may be
// overwritten. AssumeYes authorises it unconditionally; otherwise Confirm is
// consulted, and a nil Confirm fails closed.
func confirmCIOverwrite(opts CIOptions) (bool, error) {
	if opts.AssumeYes {
		return true, nil
	}
	if opts.Confirm == nil {
		return false, nil
	}
	return opts.Confirm()
}

// RenderCIResult produces the human-readable summary printed after an
// `eject ci` run. It is side-effect free.
func RenderCIResult(res *CIResult) string {
	var b strings.Builder
	switch {
	case res.Unchanged:
		_, _ = fmt.Fprintf(&b,
			"ci.yaml already holds the full inline orchestration at %s; nothing to do.\n",
			res.Path)
		return b.String()
	case res.Aborted:
		_, _ = fmt.Fprintf(&b,
			"Aborted: kept the existing %s unchanged (overwrite declined).\n", res.Path)
		return b.String()
	}

	verb := "Expanded"
	if res.Created {
		verb = "Wrote"
	}
	_, _ = fmt.Fprintf(&b,
		"%s the full inline CI orchestration to %s (you now own it).\n", verb, res.Path)
	_, _ = fmt.Fprintf(&b,
		"generate/update will no longer manage it; it is excluded from drift.\n")
	return b.String()
}
