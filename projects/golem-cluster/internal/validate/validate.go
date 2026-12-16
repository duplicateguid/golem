// Package validate checks the values a new cluster entry is made of.
package validate

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// clusterNameRe matches valid cluster name characters: alphanumeric and hyphens.
var clusterNameRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$`)

// ClusterName checks that name holds only letters, digits and inner hyphens.
func ClusterName(name string) error {
	if !clusterNameRe.MatchString(name) {
		return fmt.Errorf("invalid cluster name %q: use letters, digits and hyphens", name)
	}
	return nil
}

// Registries trims, drops empty entries and removes duplicates, keeping the
// order, then validates what is left. An empty list is allowed.
func Registries(in []string) ([]string, error) {
	var out []string
	for _, reg := range in {
		reg = strings.TrimSpace(reg)
		if reg == "" || slices.Contains(out, reg) {
			continue
		}
		if err := Registry(reg); err != nil {
			return nil, err
		}
		out = append(out, reg)
	}
	return out, nil
}

// hostnamePattern matches a dot separated hostname of labels made of letters,
// digits and hyphens. It deliberately excludes "/" and "." as a path segment,
// so a value can never escape a directory it is joined into.
var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

// Registry checks that a registry address is a bare host or host:port.
// Registry values are used as image reference prefixes and may be joined into
// filesystem paths by other tools, so anything that is not a plain host or
// host:port is rejected up front.
func Registry(registry string) error {
	registry = strings.TrimSpace(registry)
	if registry == "" {
		return fmt.Errorf("registry cannot be empty")
	}

	host, err := registryHost(registry)
	if err != nil {
		return fmt.Errorf("invalid registry %q: %w", registry, err)
	}
	if !isValidRegistryHost(host) {
		return fmt.Errorf("invalid registry %q: %q is not a valid hostname or IP address", registry, host)
	}
	return nil
}

// registryHost strips an optional port from a registry address and returns the
// host portion. An IPv6 literal is bracketed, per RFC 3986 and Docker's own
// registry syntax, so "[2001:db8::1]:5000" and "[2001:db8::1]" both yield
// "2001:db8::1".
func registryHost(registry string) (string, error) {
	if h, port, err := net.SplitHostPort(registry); err == nil {
		if err := validateRegistryPort(port); err != nil {
			return "", err
		}
		// SplitHostPort strips the brackets, so check the original for them.
		return h, requireIPIfBracketed(registry, h)
	}
	if strings.HasPrefix(registry, "[") && strings.HasSuffix(registry, "]") {
		h := strings.TrimSuffix(strings.TrimPrefix(registry, "["), "]")
		return h, requireIPIfBracketed(registry, h)
	}
	if strings.Contains(registry, ":") {
		return "", fmt.Errorf("expected host or host:port (bracket an IPv6 literal, e.g. [2001:db8::1]:5000)")
	}
	return registry, nil
}

// requireIPIfBracketed rejects brackets around anything but an IP literal,
// which is the only thing they mean in a registry address.
func requireIPIfBracketed(registry, host string) error {
	if !strings.HasPrefix(registry, "[") {
		return nil
	}
	if net.ParseIP(host) == nil {
		return fmt.Errorf("%q is bracketed but is not an IP literal", host)
	}
	return nil
}

// isValidRegistryHost accepts an IP literal or a DNS hostname. Neither form
// can contain a path separator or be a relative path element, which is what
// keeps a registry safe to use as a directory name.
func isValidRegistryHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	return validateHostname(host) == nil
}

// DNS size limits. A label that exceeds maxLabelLen, or a name that exceeds
// maxHostnameLen, cannot resolve, so accepting one only defers the failure to
// whatever tries to use it.
const (
	maxLabelLen    = 63
	maxHostnameLen = 253
)

// validateHostname checks that host is a syntactically valid DNS name of a
// resolvable size.
func validateHostname(host string) error {
	if !hostnamePattern.MatchString(host) {
		return fmt.Errorf("%q is not a valid hostname", host)
	}
	if len(host) > maxHostnameLen {
		return fmt.Errorf("%q is %d characters; a hostname may be at most %d", host, len(host), maxHostnameLen)
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > maxLabelLen {
			return fmt.Errorf("label %q is %d characters; a DNS label may be at most %d", label, len(label), maxLabelLen)
		}
	}
	return nil
}

// validateRegistryPort checks that port is a decimal number in range.
func validateRegistryPort(port string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port %q must be a number between 1 and 65535", port)
	}
	return nil
}
