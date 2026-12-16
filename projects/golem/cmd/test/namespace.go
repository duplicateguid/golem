package test

import (
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"

	"github.com/spf13/cobra"
)

// namespace backs --namespace/-n on 'gol test', 'gol test charts' and
// 'gol test chart <name>'. A release installed with 'gol deploy
// --namespace' is only found by a helm test that looks in the same namespace.
var namespace string

// addNamespaceFlag registers --namespace/-n on cmd, bound to namespace.
func addNamespaceFlag(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&namespace, "namespace", "n", "", "Kubernetes namespace the chart releases were installed into (default: the kube-context's namespace)")
}

// testChartsVars builds the task variables for the test-charts task.
// NAMESPACE_ARG is set only when --namespace was given, so the generated task
// otherwise expands it to its declared empty default.
func testChartsVars(clusterName string) map[string]string {
	vars := map[string]string{
		"CLUSTER_ARG": "--cluster " + clusterName,
	}
	if namespace != "" {
		vars["NAMESPACE_ARG"] = "--namespace " + namespace
	}
	if deps.Verbose() {
		vars["VERBOSE_ARG"] = "-v"
	}
	return vars
}

// exportTestNamespaceHandoff publishes --namespace to the child 'gol test
// chart' processes the test-charts task runs, so each can refuse a namespace
// other than the one asked for.
func exportTestNamespaceHandoff() func() {
	return cmdutil.ExportHandoff(cmdutil.TestNamespaceHandoffEnv, namespace)
}

// namespaceNote renders the namespace half of the target line.
func namespaceNote(ns string) string {
	if ns == "" {
		return ", namespace from kube-context"
	}
	return ", namespace " + ns
}
