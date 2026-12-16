package eject

import (
	"fmt"
	"strings"
)

// RenderWorkflowResult produces the human-readable summary printed after an
// `eject workflow` run. It reports whether the workflow was newly written and
// stamped, only stamped (an existing generated file), or already owned. It is
// side-effect free.
func RenderWorkflowResult(res *WorkflowResult) string {
	var b strings.Builder
	if res.AlreadyOwned {
		_, _ = fmt.Fprintf(&b,
			"Workflow %q is already ejected (owned via golem:keep at %s).\n",
			res.Name, res.Path)
		return b.String()
	}

	detail := "golem:keep marker added"
	if res.Wrote {
		detail = "written + golem:keep marker added"
	}
	_, _ = fmt.Fprintf(&b, "Ejected workflow %q → %s (%s).\n", res.Name, res.Path, detail)
	_, _ = fmt.Fprintf(&b, "generate/update will no longer manage it; you now own %s.\n", res.Path)
	return b.String()
}
