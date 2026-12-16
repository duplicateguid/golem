package registry

import (
	"fmt"
	"sort"
	"strings"
)

// shellMeta are characters that force single-quoting in rendered curl commands.
const shellMeta = " \t\n'\"\\$&|;<>()*?[]#~`!="

// shellQuote single-quotes s when needed so the rendered command is safe to
// copy-paste into a POSIX shell. An empty string renders as a pair of single
// quote characters.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, shellMeta) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// curlCommand renders an HTTP request as an equivalent, copy-pasteable curl
// command for verbose output. Credentials are shown as credHint (a display-only
// placeholder such as "$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT"), never the real
// secret. When the request carries a body, it is referenced via --data-binary
// with a trailing comment noting its size.
func curlCommand(method, url, credHint string, headers map[string]string, bodyLen int) string {
	parts := []string{"curl", "-sS"}
	if credHint != "" {
		parts = append(parts, "-u", shellQuote(credHint))
	}
	if method != "GET" {
		parts = append(parts, "-X", method)
	}
	for _, k := range sortedKeys(headers) {
		parts = append(parts, "-H", shellQuote(k+": "+headers[k]))
	}
	if bodyLen > 0 {
		parts = append(parts, "--data-binary", "@manifest.json")
	}
	parts = append(parts, shellQuote(url))

	cmd := strings.Join(parts, " ")
	if bodyLen > 0 {
		cmd += fmt.Sprintf("   # manifest.json = %d bytes", bodyLen)
	}
	return cmd
}

// sortedKeys returns the map keys in deterministic order.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
