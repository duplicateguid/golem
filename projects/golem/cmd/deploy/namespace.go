package deploy

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"

	"github.com/spf13/cobra"
)

// namespaceHandoffEnv carries the namespace flags a parent 'gol deploy' or
// 'gol deploy charts' was given down to each 'gol deploy chart' the
// install-charts task runs, so the child can check it actually received them.
const namespaceHandoffEnv = "GOLEM_DEPLOY_NAMESPACE_ARG"

// namespace and createNamespace back --namespace/-n and --create-namespace on
// every deploy surface that installs charts: 'gol deploy', 'gol deploy
// charts' and 'gol deploy chart <name>'. One pair of variables serves all
// three so the plural and root surfaces forward exactly what the singular one
// would have applied.
//
// Namespace is deliberately per-invocation and never resolved from config: with
// no resolution step there is nothing that can resolve to a namespace the user
// did not name, so the target stated before an install is always the one given
// on the command line.
var (
	namespace       string
	createNamespace bool
)

// addNamespaceFlags registers --namespace/-n and --create-namespace on cmd,
// bound to the shared namespace variables.
func addNamespaceFlags(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&namespace, "namespace", "n", "", "Kubernetes namespace for Helm installation")
	cmd.Flags().BoolVar(&createNamespace, "create-namespace", false, "Create the namespace if it does not exist")
}

// resetNamespaceFlags clears the shared namespace variables so a freshly built
// command tree does not inherit values from a previous one.
func resetNamespaceFlags() {
	namespace = ""
	createNamespace = false
}

// installNamespaceArg renders NAMESPACE_ARG for the install-charts task: the
// flags 'gol deploy chart' needs to install into the requested namespace.
// It is empty when neither flag was given, so the generated task expands the
// variable to its declared empty default.
func installNamespaceArg() string {
	arg := testNamespaceArg()
	if createNamespace {
		if arg != "" {
			arg += " "
		}
		arg += "--create-namespace"
	}
	return arg
}

// testNamespaceArg renders NAMESPACE_ARG for the test-charts task. It carries
// only --namespace: a chart installed into a namespace has to be tested there
// or 'helm test' cannot find the release, but --create-namespace means nothing
// to a test.
func testNamespaceArg() string {
	if namespace == "" {
		return ""
	}
	return "--namespace " + namespace
}

// exportNamespaceHandoff publishes the parent's namespace flags to the child
// 'gol deploy chart' processes install-charts runs, and --namespace to the
// child 'gol test chart' processes test-charts runs, for the duration of a
// deploy. It returns the cleanup that restores the previous environment.
func exportNamespaceHandoff() func() {
	restoreInstall := cmdutil.ExportHandoff(namespaceHandoffEnv, installNamespaceArg())
	restoreTest := cmdutil.ExportHandoff(cmdutil.TestNamespaceHandoffEnv, namespace)
	return func() {
		restoreTest()
		restoreInstall()
	}
}

// checkNamespaceHandoff refuses a 'gol deploy chart' run by install-charts
// that did not receive the namespace flags its parent was given. An
// install-charts task generated before NAMESPACE_ARG existed drops them, and
// the chart would otherwise be installed into the kube-context's namespace —
// a wrong-target write that still exits 0.
func checkNamespaceHandoff(chartName string) error {
	want := os.Getenv(namespaceHandoffEnv)
	if want == "" {
		return nil
	}
	if got := installNamespaceArg(); got != want {
		return fmt.Errorf(
			"refusing to install %q: the parent deploy was given %q but this 'gol deploy chart' received %q — "+
				"add {{.NAMESPACE_ARG}} to every 'gol deploy chart' line in the install-charts task "+
				"(or accept the 'gol update workspace' suggestion)",
			chartName, want, got)
	}
	return nil
}
