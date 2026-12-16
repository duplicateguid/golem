package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"
)

// SBOMOutputDir is the default directory for SBOM artifacts.
var SBOMOutputDir = "artifacts/sboms"

// GenerateImageSBOM runs syft against a built container image and writes
// an SPDX JSON SBOM to <outputDir>/<imageName>-<imageTag>-sbom.spdx.json.
// imageName is the image name (e.g. "myapp") and imageTag is the version
// tag (e.g. "1.0.0"). The scan target uses the imageTag since golem
// never produces a bare "latest" tag — builds are tagged with semver,
// partial-version (e.g. "2-latest"), or pre-release (e.g. "latest-dev").
//
// The SPDX JSON output format is standardized across the build-time SBOM
// path and the orion-actions security (syft/grype) PR-time path so the two
// do not diverge.
func GenerateImageSBOM(imageName, imageTag, outputDir string) error {
	absDir, err := filepath.Abs(outputDir)
	if err != nil {
		return fmt.Errorf("resolving SBOM output directory: %w", err)
	}

	if err := os.MkdirAll(absDir, 0755); err != nil {
		return fmt.Errorf("creating SBOM output directory: %w", err)
	}

	sanitized := strings.ReplaceAll(imageName, "/", "-")
	outFile := filepath.Join(absDir, fmt.Sprintf("%s-%s-sbom.spdx.json", sanitized, imageTag))

	log.Infof("Generating SBOM for image %s:%s -> %s", imageName, imageTag, outFile)

	args := []string{
		"scan", fmt.Sprintf("%s:%s", imageName, imageTag),
		"--output", fmt.Sprintf("spdx-json=%s", outFile),
	}

	return runSyft(args...)
}

// GenerateRepoSBOM runs syft against the repository filesystem and writes
// an SPDX JSON SBOM to <outputDir>/<repoName>-<semver>-sbom.spdx.json.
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

	outFile := filepath.Join(absDir, fmt.Sprintf("%s-%s-sbom.spdx.json", repoName, semver))

	log.Infof("Generating repository SBOM -> %s", outFile)

	args := []string{
		"scan", fmt.Sprintf("dir:%s", absRoot),
		"--source-name", repoName,
		"--source-version", semver,
		"--output", fmt.Sprintf("spdx-json=%s", outFile),
	}

	return runSyft(args...)
}

// runSyft executes a syft CLI command inside the TUI runner (when a TTY
// is available) so that output is shown as a compact spinner view. If the
// command fails the full log is dumped automatically.
func runSyft(args ...string) error {
	label := fmt.Sprintf("syft %s %s", args[0], args[1])
	cmd := exec.Command("syft", args...)
	return Runner.RunCmd(label, cmd)
}
