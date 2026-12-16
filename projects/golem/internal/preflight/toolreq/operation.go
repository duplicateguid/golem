package toolreq

import "fmt"

// Operation names a coarse unit of Golem work that a command performs. A requirement lists the operations it is needed for, so a command is
// checked only for the tools its own work can invoke: `gol build go` does
// not demand syft and grype it never runs.
//
// The vocabulary used to live next to the embedded aqua manifest's `tags`. Core
// no longer embeds a manifest, so the operations now live with the
// ranges they scope.
type Operation int

const (
	// OpBuild compiles project sources and builds container images.
	OpBuild Operation = iota
	// OpTest runs project and deployment test suites.
	OpTest
	// OpSBOM generates software bills of materials.
	OpSBOM
	// OpScan scans SBOMs and filesystems for vulnerabilities.
	OpScan
	// OpDeploy applies workloads to a cluster.
	OpDeploy
	// OpPublish pushes built artifacts to their registries.
	OpPublish
	// OpVersion resolves repository version metadata.
	OpVersion
)

// String returns the stable spelling of the operation. It is recorded in the
// preflight success stamp, so it must not change for an existing operation.
// The switch is exhaustive over the enum.
func (o Operation) String() string {
	switch o {
	case OpBuild:
		return "build"
	case OpTest:
		return "test"
	case OpSBOM:
		return "sbom"
	case OpScan:
		return "scan"
	case OpDeploy:
		return "deploy"
	case OpPublish:
		return "publish"
	case OpVersion:
		return "version"
	default:
		return fmt.Sprintf("Operation(%d)", int(o))
	}
}

// AllOperations returns every declared operation in enum order. It is the
// conservative fallback for a command with no declared operation scope: such a
// command is checked against every required tool, so an unmapped command can
// never be under-checked.
func AllOperations() []Operation {
	return []Operation{
		OpBuild, OpTest, OpSBOM, OpScan,
		OpDeploy, OpPublish, OpVersion,
	}
}
