package cmdutil

import (
	"fmt"
	"os"
)

// TestNamespaceHandoffEnv carries the namespace a parent 'gol deploy',
// 'gol deploy charts', 'gol test' or 'gol test charts' was given down
// to each 'gol test chart' the test-charts task runs, so the child can
// refuse to test a namespace other than the one asked for. A test-charts task
// generated before NAMESPACE_ARG existed drops the flag, and 'helm test'
// would otherwise run against a same-named release in the kube-context's
// namespace and could pass.
const TestNamespaceHandoffEnv = "GOLEM_TEST_NAMESPACE"

// ExportHandoff sets key to value for the duration of a parent command, and
// returns the cleanup that restores the previous environment. An empty value
// unsets key, so a value inherited from an outer process is never checked
// against flags this invocation did not receive.
func ExportHandoff(key, value string) func() {
	prev, hadPrev := os.LookupEnv(key)
	if value != "" {
		_ = os.Setenv(key, value)
	} else {
		_ = os.Unsetenv(key)
	}
	return func() {
		if hadPrev {
			_ = os.Setenv(key, prev)
		} else {
			_ = os.Unsetenv(key)
		}
	}
}

// CheckTestNamespaceHandoff refuses a 'gol test chart' run whose
// --namespace differs from the one its parent exported. It is a no-op when no
// parent exported one.
func CheckTestNamespaceHandoff(chartName, namespace string) error {
	want := os.Getenv(TestNamespaceHandoffEnv)
	if want == "" || want == namespace {
		return nil
	}
	return fmt.Errorf(
		"refusing to test %q: the parent command was given --namespace %s but this 'gol test chart' received %q — "+
			"add {{.NAMESPACE_ARG}} to every 'gol test chart' line in the test-charts task "+
			"(or accept the 'gol update workspace' suggestion)",
		chartName, want, namespace)
}
