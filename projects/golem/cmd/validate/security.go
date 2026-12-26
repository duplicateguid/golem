package validate

import (
	"fmt"
	"os"

	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/ejectcli"
	internalvalidate "udit.ca/golem/internal/validate"

	"github.com/spf13/cobra"
)

var scanSecurityFn = internalvalidate.ScanSecurity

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

			if err := scanSecurityFn(workDir, "artifacts/sboms"); err != nil {
				return fmt.Errorf("security scan failed: %w", err)
			}
			return nil
		}),
	}

	securityEjectFlags.Register(cmd)

	return cmd
}
