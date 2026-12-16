package deploy

import (
	"fmt"
	"io"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// checkAlignmentFn compares the target cluster's kube-context with kubectl's
// current-context — injectable for testing.
var checkAlignmentFn = config.CheckKubeContextAlignment

// allowContextMismatch is the --allow-context-mismatch flag value.
var allowContextMismatch bool

const flagAllowContextMismatch = "allow-context-mismatch"

// enforceContextAlignment guards a deploy against active-cluster /
// kube-context drift. Golem resolves its target from active-cluster while raw
// kubectl and helm (consumer Taskfiles, ejected steps) act on kubectl's
// current-context, so a deploy that proceeds while they disagree can write to a
// different cluster than the one it reports.
//
//   - drifted: refuse, unless --allow-context-mismatch or a plan preview, in
//     which case it is a warning (a preview never executes, so it never refuses)
//   - unknown (or unreadable): warn only
//   - aligned / not-applicable: silent
func enforceContextAlignment(w io.Writer, clusterName string, preview bool) error {
	a, err := checkAlignmentFn(clusterName)
	if err != nil {
		_, _ = fmt.Fprintf(w, "Warning: could not verify kube context for cluster %q: %v\n", clusterName, err)
		return nil
	}

	switch a.State {
	case config.AlignmentAligned, config.AlignmentNotApplicable:
		return nil
	case config.AlignmentUnknown:
		_, _ = fmt.Fprintf(w, "Warning: could not determine the kubectl current-context to verify it matches "+
			"cluster %q (expected %q)\n", a.Cluster, a.ExpectedContext)
		return nil
	case config.AlignmentDrifted:
		return handleDrift(w, a, preview)
	default:
		return nil
	}
}

func handleDrift(w io.Writer, a config.Alignment, preview bool) error {
	if preview || allowContextMismatch {
		_, _ = fmt.Fprintf(w, "Warning: kubectl context %q does not match cluster %q (expected %q) — %s\n",
			a.CurrentContext, a.Cluster, a.ExpectedContext, a.Remedy)
		return nil
	}
	return fmt.Errorf("refusing to deploy: kubectl current-context is %q but cluster %q expects %q — %s; "+
		"or pass --%s to deploy anyway",
		a.CurrentContext, a.Cluster, a.ExpectedContext, a.Remedy, flagAllowContextMismatch)
}
