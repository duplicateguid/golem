package builder

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// dockerEnvFlag is the Docker CLI flag used to pass an environment variable
// into a container, e.g. "-e KEY=VALUE".
const dockerEnvFlag = "-e"

// envKeyPattern matches valid POSIX-style environment variable names: a
// leading letter or underscore, followed by letters, digits, or underscores.
var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateEnvVars checks that every entry in env is either "KEY=VALUE" or a
// bare "KEY" (meaning "inherit KEY from the host environment", which Docker
// supports via a valueless -e KEY). The key portion of every entry must
// match envKeyPattern. Only the first "=" splits key from value, so values
// may themselves contain "=". An empty slice is valid. Returns an actionable
// error naming the offending entry on the first invalid one found.
func ValidateEnvVars(env []string) error {
	for _, entry := range env {
		key := entry
		if idx := strings.Index(entry, "="); idx >= 0 {
			key = entry[:idx]
		}
		if !envKeyPattern.MatchString(key) {
			return fmt.Errorf("invalid environment variable %q: key must match %s", entry, envKeyPattern.String())
		}
	}
	return nil
}

// DockerEnvArgs renders env entries ("KEY=VALUE" or bare "KEY") as repeated
// Docker "-e" arguments, e.g. []string{"KEY=VALUE", "OTHER"} becomes
// []string{"-e", "KEY=VALUE", "-e", "OTHER"}. Returns nil for an empty or
// nil input so callers can unconditionally
// append(args, DockerEnvArgs(...)...) with no change to the default arg
// list. Callers should append the result AFTER golem's own -e flags so
// caller-supplied values win (Docker's last -e for a given key wins).
func DockerEnvArgs(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	args := make([]string, 0, len(env)*2)
	for _, entry := range env {
		args = append(args, dockerEnvFlag, entry)
	}
	return args
}

// resolveLocalEnv renders ExtraEnv entries as "KEY=VALUE" strings suitable for
// exec.Cmd.Env. A bare "KEY" entry (no "=") means "inherit from the host", so
// it is resolved via os.LookupEnv and dropped entirely when unset — mirroring
// how Docker treats a valueless -e KEY. Returns nil for an empty input so the
// command environment is untouched by default.
func resolveLocalEnv(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	resolved := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.Contains(entry, "=") {
			resolved = append(resolved, entry)
			continue
		}
		if value, ok := os.LookupEnv(entry); ok {
			resolved = append(resolved, entry+"="+value)
		}
	}
	return resolved
}
