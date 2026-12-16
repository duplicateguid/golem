package cmdutil

import (
	"fmt"
	"regexp"
)

// maxNamespaceLength is the Kubernetes limit on a namespace name (an RFC 1123
// DNS label).
const maxNamespaceLength = 63

// namespaceRe matches an RFC 1123 DNS label: lowercase alphanumerics and '-',
// starting and ending with an alphanumeric.
var namespaceRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// ValidateNamespace rejects a --namespace value Kubernetes would not accept.
// It runs before the value is placed into NAMESPACE_ARG, which the generated
// install-charts and test-charts tasks expand unquoted into a shell command
// line: a value that is not a DNS label could otherwise be run by the task
// shell before Helm ever sees it. An empty value is valid and means the
// kube-context's namespace.
func ValidateNamespace(namespace string) error {
	if namespace == "" {
		return nil
	}
	if len(namespace) > maxNamespaceLength || !namespaceRe.MatchString(namespace) {
		return fmt.Errorf("invalid --namespace %q: a Kubernetes namespace must be at most %d characters of "+
			"lowercase letters, digits and '-', starting and ending with a letter or digit",
			namespace, maxNamespaceLength)
	}
	return nil
}
