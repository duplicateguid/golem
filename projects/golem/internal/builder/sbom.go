package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"

	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/scanpaths"
)

// sbomFileSuffix ends the name of every SBOM file golem writes.
const sbomFileSuffix = "-sbom.spdx.json"

// SBOMOutputDir is the default directory for SBOM artifacts.
var SBOMOutputDir = "artifacts/sboms"

// GenerateImageSBOM runs syft against a built container image and writes
// an SPDX JSON SBOM to <outputDir>/<imageName>-<imageTag>-sbom.spdx.json.
// imageName is the image name (e.g. "myapp") and imageTag is the version
// tag (e.g. "1.0.0"). The scan target uses the imageTag since golem
// never produces a bare "latest" tag — builds are tagged with semver,
// partial-version (e.g. "2-latest"), or pre-release (e.g. "latest-dev").
//
// The SPDX JSON output format is the one the release attaches, so every SBOM
// path emits it and none diverges.
func GenerateImageSBOM(imageName, imageTag, outputDir string) error {
	absDir, err := filepath.Abs(outputDir)
	if err != nil {
		return fmt.Errorf("resolving SBOM output directory: %w", err)
	}

	if err := os.MkdirAll(absDir, 0755); err != nil {
		return fmt.Errorf("creating SBOM output directory: %w", err)
	}

	sanitized := strings.ReplaceAll(imageName, "/", "-")
	outFile := filepath.Join(absDir, fmt.Sprintf("%s-%s%s", sanitized, imageTag, sbomFileSuffix))

	log.Infof("Generating SBOM for image %s:%s -> %s", imageName, imageTag, outFile)

	args := []string{
		"scan", fmt.Sprintf("%s:%s", imageName, imageTag),
		"--output", fmt.Sprintf("spdx-json=%s", outFile),
	}

	return runSyft(args...)
}

// GenerateRepoSBOM runs syft against the repository filesystem and writes
// an SPDX JSON SBOM to <outputDir>/<repoName>-<semver>-sbom.spdx.json.
//
// Paths that are not the checked-out source or current build output (see
// scanpaths.Resolve) are excluded.
func GenerateRepoSBOM(repoRoot, repoName, semver, outputDir string) error {
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolving repo root: %w", err)
	}

	absDir, err := filepath.Abs(outputDir)
	if err != nil {
		return fmt.Errorf("resolving SBOM output directory: %w", err)
	}

	if err := os.MkdirAll(absDir, 0755); err != nil {
		return fmt.Errorf("creating SBOM output directory: %w", err)
	}

	outFile := filepath.Join(absDir, fmt.Sprintf("%s-%s%s", repoName, semver, sbomFileSuffix))

	log.Infof("Generating repository SBOM -> %s", outFile)

	args := []string{
		"scan", fmt.Sprintf("dir:%s", absRoot),
		"--source-name", repoName,
		"--source-version", semver,
		"--output", fmt.Sprintf("spdx-json=%s", outFile),
	}
	args = append(args, repoExcludeArgs(absRoot)...)

	return runSyft(args...)
}

// repoExcludeArgs returns the --exclude arguments of a repository scan and says
// what they skip. `gol build` logs errors only, so the warning is one and the
// count goes to stdout.
func repoExcludeArgs(absRoot string) []string {
	if scanpaths.ExclusionsUnreliable(absRoot) {
		log.Error("syft ignores exclusions for this repository, so the SBOM may list stale build output and worktrees; "+
			"the repository path, or the path it links to, contains one of "+scanpaths.UnescapableInRoot, "root", absRoot)
	}

	paths := scanpaths.Resolve(absRoot)
	cmdlog.Printf("Skipping %d path(s) in the repository SBOM\n", len(paths))

	args := make([]string, 0, 2*len(paths))
	for _, p := range paths {
		log.Debug("Skipped in the repository SBOM", "path", p.Rel)
		args = append(args, "--exclude", p.Glob())
	}
	return args
}

// runSyft executes a syft CLI command inside the TUI runner (when a TTY
// is available) so that output is shown as a compact spinner view. If the
// command fails the full log is dumped automatically.
func runSyft(args ...string) error {
	label := fmt.Sprintf("syft %s %s", args[0], args[1])
	cmd := exec.Command("syft", args...)
	return Runner.RunCmd(label, cmd)
}
