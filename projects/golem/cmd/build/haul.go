package build

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/hauler"

	"github.com/spf13/cobra"
)

// Package-level function variables for testability.
var (
	haulerSyncManifestFn = func(r *hauler.Runner, manifest string) error { return r.SyncManifest(manifest) }
	haulerAddChartFn     = func(r *hauler.Runner, name, repo, version string) error {
		return r.AddChart(name, repo, version)
	}
	haulerSaveBundleFn    = func(r *hauler.Runner, dest string) error { return r.Save(dest) }
	parseHaulerManifestFn = hauler.ParseHaulerManifest
	readOCIIndexFn        = func(storeDir string) (*hauler.OCIIndex, error) { return hauler.ReadOCIIndex(storeDir) }
	writeOCIIndexFn       = func(storeDir string, idx *hauler.OCIIndex) error {
		return hauler.WriteOCIIndex(storeDir, idx)
	}
	mkdirAllFn  = os.MkdirAll
	readFileFn  = os.ReadFile
	writeFileFn = os.WriteFile
)

func newHaulCmd() *cobra.Command {
	var (
		componentFile string
		output        string
		storeDir      string
	)

	cmd := &cobra.Command{
		Use:   "haul",
		Short: "Build a haul from a component manifest",
		Long: `Build a haul by syncing a hauler component manifest into a local store
and saving it as a compressed .tar.zst archive.

The component manifest is a YAML file that declares the container images,
Helm charts, and files to include in the haul. By default, golem looks
for a file matching *.component.yaml in the repository root.

Examples:
  gol build haul
  gol build haul --component-file my-app.component.yaml
  gol build haul --output ./artifacts/haul/my-bundle.tar.zst`,
		RunE: cmdlog.WrapRunE("build", nil, func(cmd *cobra.Command, args []string) error {
			return executeBuildHaul(componentFile, output, storeDir)
		}),
	}

	cmd.Flags().StringVar(&componentFile, "component-file", "", "Path to the hauler component manifest (default: auto-detect *.component.yaml)")
	cmd.Flags().StringVar(&output, "output", "./artifacts/haul/bundle.tar.zst", "Output path for the bundle archive")
	cmd.Flags().StringVar(&storeDir, "store-dir", "./artifacts/haul/store", "Hauler store directory")

	return cmd
}

func executeBuildHaul(componentFile, output, storeDir string) error {
	// Auto-detect component file if not specified
	if componentFile == "" {
		matches, err := filepath.Glob("*.component.yaml")
		if err != nil {
			return fmt.Errorf("failed to search for component manifest: %w", err)
		}
		if len(matches) == 0 {
			return fmt.Errorf("no *.component.yaml found in current directory; use --component-file to specify one")
		}
		if len(matches) > 1 {
			return fmt.Errorf("multiple component manifests found (%s); use --component-file to specify one", matches)
		}
		componentFile = matches[0]
	}

	cmdlog.Printf("Using component manifest: %s\n", componentFile)

	// Resolve environment variables in the manifest (e.g. ${HELM_REPO}, ${VERSION}).
	raw, err := readFileFn(componentFile)
	if err != nil {
		return fmt.Errorf("failed to read component manifest: %w", err)
	}
	resolved := os.ExpandEnv(string(raw))
	resolvedFile := filepath.Join(storeDir, "resolved-manifest.yaml")

	// Ensure store directory exists (needed before writing the resolved manifest)
	if err := mkdirAllFn(storeDir, 0755); err != nil {
		return fmt.Errorf("failed to create store directory: %w", err)
	}

	if err := writeFileFn(resolvedFile, []byte(resolved), 0644); err != nil {
		return fmt.Errorf("failed to write resolved manifest: %w", err)
	}
	cmdlog.Printf("Resolved manifest written to %s\n", resolvedFile)

	// Ensure output directory exists
	if err := mkdirAllFn(filepath.Dir(output), 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	runner := hauler.NewRunner(storeDir)

	// Step 1: Sync resolved manifest into store.
	cmdlog.Println("Syncing component manifest into hauler store...")
	if err := haulerSyncManifestFn(runner, resolvedFile); err != nil {
		return fmt.Errorf("hauler store sync failed: %w", err)
	}

	// Step 1b: Fix hauler's OCI name-collision bug.
	if err := fixOCICollisions(runner, storeDir, []byte(resolved)); err != nil {
		return err
	}

	// Step 2: Save store to bundle.
	cmdlog.Printf("Saving haul bundle to %s...\n", output)
	if err := haulerSaveBundleFn(runner, output); err != nil {
		return fmt.Errorf("hauler store save failed: %w", err)
	}

	cmdlog.Printf("Haul built successfully: %s\n", output)
	return nil
}

// fixOCICollisions works around hauler's OCI name-collision bug.
//
// hauler store sync stores image refs using SHORT names — registry host
// stripped — e.g. "my-chart:1.0.0" instead of
// "registry.example.com/my-chart:1.0.0". When a Helm chart shares the
// same name:version (stored as "hauler/my-chart:1.0.0"), hauler
// normalises both to the same key, so one silently overwrites the other.
//
// Additionally, the store is intentionally kept between deploys to reuse
// cached image blobs. This causes old chart versions (e.g. .89, .90) to
// accumulate in the index, and the saved bundle would then carry multiple
// versions of the same chart.
//
// Fix (applied once, before adding charts):
//  1. Normalize image refs — restore the registry host that hauler stripped,
//     making image and chart refs distinct so both can coexist.
//  2. Remove old chart versions — clear stale chart entries so only the
//     current version ends up in the saved bundle.
//  3. Re-add all charts explicitly.
func fixOCICollisions(runner *hauler.Runner, storeDir string, manifest []byte) error {
	parsed, err := parseHaulerManifestFn(manifest)
	if err != nil {
		return fmt.Errorf("parsing component manifest: %w", err)
	}
	if len(parsed.Charts) == 0 {
		return nil
	}

	idx, err := readOCIIndexFn(storeDir)
	if err != nil {
		return fmt.Errorf("reading OCI index: %w", err)
	}

	modified := normalizeImageRefsInIndex(idx, parsed.Images)
	modified = removeStaleChartVersions(idx, parsed.Charts) || modified

	if modified {
		if err := writeOCIIndexFn(storeDir, idx); err != nil {
			return fmt.Errorf("writing updated OCI index: %w", err)
		}
	}

	return addChartsToStore(runner, parsed.Charts)
}

// normalizeImageRefsInIndex restores the full-registry image names that hauler
// stripped, making image refs distinct from chart refs of the same name.
func normalizeImageRefsInIndex(idx *hauler.OCIIndex, images []hauler.HaulerImage) bool {
	if len(images) == 0 {
		return false
	}
	imageNames := make([]string, len(images))
	for i, img := range images {
		imageNames[i] = img.Name
	}
	if hauler.NormalizeImageRefs(idx, imageNames) {
		cmdlog.Println("Normalizing image refs in OCI index to prevent name-collision with charts...")
		return true
	}
	return false
}

// removeStaleChartVersions removes old chart versions from the OCI index so
// only the current version ends up in the saved bundle.
func removeStaleChartVersions(idx *hauler.OCIIndex, charts []hauler.HaulerChart) bool {
	removed := false
	for _, chart := range charts {
		if hauler.RemoveChartRefs(idx, chart.Name) {
			cmdlog.Printf("Removing old chart versions of %q from OCI index...\n", chart.Name)
			removed = true
		}
	}
	return removed
}

// addChartsToStore explicitly re-adds each chart to the hauler store.
func addChartsToStore(runner *hauler.Runner, charts []hauler.HaulerChart) error {
	for _, chart := range charts {
		cmdlog.Printf("Adding chart %s@%s to store...\n", chart.Name, chart.Version)
		if err := haulerAddChartFn(runner, chart.Name, chart.RepoURL, chart.Version); err != nil {
			return fmt.Errorf("adding chart %q to store: %w", chart.Name, err)
		}
	}
	return nil
}
