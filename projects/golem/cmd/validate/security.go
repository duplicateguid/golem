package validate

import (
	"fmt"
	"os"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/config"
	"udit.ca/golem/internal/ejectcli"
	"udit.ca/golem/internal/preflight"
	"udit.ca/golem/internal/scans"
	internalvalidate "udit.ca/golem/internal/validate"

	"github.com/spf13/cobra"
)

var scanSecurityFn = internalvalidate.ScanAndRecord

// recordDirFlag names the flag that says where the record of a scan is saved.
const recordDirFlag = "record-dir"

// recordDir is the value of recordDirFlag.
var recordDir string

// scanRecorder returns what saves the record of a scan of workDir, or nil when it
// is not saved. A dir the user named is always used. Otherwise the record goes to
// the config directory, unless the user turned saving off or this is CI, whose
// machines are thrown away.
func scanRecorder(workDir, dir string) *scans.Recorder {
	ci := preflight.IsCI()
	if dir != "" {
		return scans.NewRecorder(dir, workDir, cmdlog.Version, ci)
	}
	if ci || !config.SaveStats() {
		return nil
	}
	rec := scans.NewRecorder(scans.Dir(), workDir, cmdlog.Version, ci)
	rec.Prepare = config.EnsureConfigDir
	return rec
}

var securityEjectFlags ejectcli.Flags

func newSecurityCmd() *cobra.Command {
	securityEjectFlags = ejectcli.Flags{}
	cmd := &cobra.Command{
		Use:   "security",
		Short: "Run security validation",
		Long: `Run security scans using the locally-installed grype binary.

If SBOMs exist in artifacts/sboms/ (produced by the build pipeline), each
SBOM is scanned individually. The build also writes a syft-json scan SBOM to
artifacts/sboms/scan/. When scan/<name>.syft.json lists the same packages and
package URLs as <name>.spdx.json, grype reads it instead, which drops Go
advisories for code that is not linked in. Otherwise grype reads the SPDX file
and the scan warns that Go findings may include unreachable code.

If that directory is empty or absent, the
repository filesystem is scanned instead. That scan skips linked git worktrees,
test results and stale build output in artifacts/, a project's pnpm store when it
only caches what is installed elsewhere in the repository, and the scan.exclude
paths of .golem.yaml and of your own config.yaml. The list in config.yaml starts
out with .git and the report folders in artifacts/.

If the directory exists but cannot be listed - a permission error, or
something other than a directory in its place - the scan fails rather than
falling back. A filesystem scan catalogues the tree with grype's own
embedded syft instead of the pinned syft that produces SBOMs, so falling
back on an unreadable directory would change the cataloguer silently.

Results are printed as a table on stdout AND saved as SARIF reports in
artifacts/sarif/security/. The scan logs which mode it used, and records it
in each report under runs[].properties.golemScanProvenance together with
the cataloguer and, for SBOM scans, the syft version that produced the SBOM
and the file grype read (scannedSbom).
If that record cannot be written, the scan fails.

What the scan found is also saved, one line per scan, in the scans folder of
the config directory, unless save-stats is false in config.yaml or this is CI.
--record-dir saves it in another directory, in CI too. Saving never changes the
result of the scan.

Use --plan to show whether this step (validate-security) currently runs a
built-in default or an overriding user-owned Taskfile task, without executing.
To override the step, define a validate-security task in taskfile.yml or a
flattened include (it is not a 'gol eject task' target).`,
		RunE: cmdlog.WrapRunE("validate", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("failed to get working directory: %w", err)
			}

			if handled, err := securityEjectFlags.Handle("validate", workDir, []string{"validate-security"}, os.Stdout); handled {
				return err
			}

			cmdlog.Println("Running security scan...")

			if err := scanSecurityFn(workDir, builder.SBOMOutputDir, scanRecorder(workDir, recordDir)); err != nil {
				return fmt.Errorf("security scan failed: %w", err)
			}
			return nil
		}),
	}

	securityEjectFlags.Register(cmd)
	cmd.Flags().StringVar(&recordDir, recordDirFlag, "",
		"Directory to save the record of the scan in, also in CI (default: scans in the config directory, not in CI)")

	return cmd
}
