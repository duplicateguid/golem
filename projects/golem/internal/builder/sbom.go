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

// Every syft run writes two files for the same catalogue:
//
//	<outputDir>/<stem>.spdx.json       the published SBOM
//	<outputDir>/scan/<stem>.syft.json  read by `gol validate security` only
//
// SPDX cannot carry the Go function symbols grype needs to drop advisories for
// code that is not linked in; syft's own format can. The scan file sits in a
// subdirectory so that patterns matching the published SBOMs do not match it.
// The scan matches the two by package id and package URL, and an id depends on
// the captured symbols, so both files must come from one run.
const (
	// SBOMStemSuffix ends the file stem of every SBOM that gol writes.
	SBOMStemSuffix = "-sbom"
	// SPDXFileSuffix ends the name of a published SBOM.
	SPDXFileSuffix = ".spdx.json"
	// ScanSBOMDir is the subdirectory holding the scan files.
	ScanSBOMDir = "scan"
	// ScanFileSuffix ends the name of a scan file.
	ScanFileSuffix = ".syft.json"
)

// captureGoSymbolsEnv makes syft record the function symbols of Go binaries. A
// syft too old to know the setting ignores it.
const captureGoSymbolsEnv = "SYFT_GOLANG_CAPTURE_SYMBOLS=all"

// SBOMOutputDir is the default directory for SBOM artifacts.
var SBOMOutputDir = "artifacts/sboms"

// GenerateImageSBOM runs syft against a built container image and writes
// an SPDX JSON SBOM to <outputDir>/<imageName>-<imageTag>-sbom.spdx.json, and
// its scan file to the scan subdirectory (see ScanSBOMDir).
// imageName is the image name (e.g. "myapp") and imageTag is the version
// tag (e.g. "1.0.0"). The scan target uses the imageTag since golem
// never produces a bare "latest" tag — builds are tagged with semver,
// partial-version (e.g. "2-latest"), or pre-release (e.g. "latest-dev").
//
// The SPDX JSON output format is the one the release attaches, so every SBOM
// path emits it and none diverges.
func GenerateImageSBOM(imageName, imageTag, outputDir string) error {
	out, err := prepareSBOMOutput(outputDir, strings.ReplaceAll(imageName, "/", "-"), imageTag)
	if err != nil {
		return err
	}

	log.Infof("Generating SBOM for image %s:%s -> %s", imageName, imageTag, out.spdx)

	args := []string{"scan", fmt.Sprintf("%s:%s", imageName, imageTag)}

	return runSyft(append(args, out.args()...)...)
}

// GenerateRepoSBOM runs syft against the repository filesystem and writes
// an SPDX JSON SBOM to <outputDir>/<repoName>-<semver>-sbom.spdx.json, and its
// scan file to the scan subdirectory (see ScanSBOMDir).
//
// Paths that are not the checked-out source or current build output (see
// scanpaths.Resolve) are excluded.
func GenerateRepoSBOM(repoRoot, repoName, semver, outputDir string) error {
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolving repo root: %w", err)
	}

	out, err := prepareSBOMOutput(outputDir, repoName, semver)
	if err != nil {
		return err
	}

	log.Infof("Generating repository SBOM -> %s", out.spdx)

	args := []string{
		"scan", fmt.Sprintf("dir:%s", absRoot),
		"--source-name", repoName,
		"--source-version", semver,
	}
	args = append(args, out.args()...)
	args = append(args, repoExcludeArgs(absRoot)...)

	return runSyft(args...)
}

// sbomOutput holds the absolute paths of the two files one syft run writes.
type sbomOutput struct {
	spdx string
	scan string
}

// prepareSBOMOutput names the files for the given subject and version, and
// creates the directories they go in.
func prepareSBOMOutput(outputDir, name, version string) (sbomOutput, error) {
	absDir, err := filepath.Abs(outputDir)
	if err != nil {
		return sbomOutput{}, fmt.Errorf("resolving SBOM output directory: %w", err)
	}

	scanDir := filepath.Join(absDir, ScanSBOMDir)
	if err := os.MkdirAll(scanDir, 0755); err != nil {
		return sbomOutput{}, fmt.Errorf("creating SBOM output directory: %w", err)
	}

	stem := fmt.Sprintf("%s-%s%s", name, version, SBOMStemSuffix)
	return sbomOutput{
		spdx: filepath.Join(absDir, stem+SPDXFileSuffix),
		scan: filepath.Join(scanDir, stem+ScanFileSuffix),
	}, nil
}

// args returns the syft arguments that write both files.
func (o sbomOutput) args() []string {
	const outputFlag = "--output"
	return []string{
		outputFlag, "spdx-json=" + o.spdx,
		outputFlag, "syft-json=" + o.scan,
	}
}

// repoExcludeArgs returns the --exclude arguments of a repository scan and says
// what they skip. `gol build` logs errors only, so the warning is one and what
// is skipped goes to stdout.
func repoExcludeArgs(absRoot string) []string {
	unreliable := scanpaths.ExclusionsUnreliable(absRoot)
	if unreliable {
		log.Error("syft ignores exclusions for this repository, so the SBOM may list stale build output and worktrees; "+
			"the repository path, or the path it links to, contains one of "+scanpaths.UnescapableInRoot, "root", absRoot)
	}

	paths := scanpaths.Resolve(absRoot)
	cmdlog.Printf("Skipping %d path(s) in the repository SBOM\n", len(paths))
	// Nothing is skipped where syft ignores the exclusions.
	if !unreliable {
		reportSkipped(paths)
	}

	args := make([]string, 0, 2*len(paths))
	for _, p := range paths {
		args = append(args, "--exclude", p.Glob())
	}
	return args
}

// reportSkipped names the paths a repository SBOM skips. One the user added goes
// to stdout with its source, as it hides packages on this machine only; the
// others are logged at debug level.
func reportSkipped(paths []scanpaths.Path) {
	const message = "Skipped in the repository SBOM"
	var others []scanpaths.Path
	for _, p := range paths {
		if p.UserAdded {
			cmdlog.Printf("%s: %s (%s)\n", message, p.Rel, scanpaths.UserSource())
			continue
		}
		others = append(others, p)
	}
	scanpaths.LogSkipped(message, others)
}

// runSyft executes a syft CLI command, with Go symbol capture on, inside the
// TUI runner (when a TTY is available) so that output is shown as a compact
// spinner view. If the command fails the full log is dumped automatically.
func runSyft(args ...string) error {
	label := fmt.Sprintf("syft %s %s", args[0], args[1])
	cmd := exec.Command("syft", args...)
	cmd.Env = append(os.Environ(), captureGoSymbolsEnv)
	return Runner.RunCmd(label, cmd)
}
