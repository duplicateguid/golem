package profile

import "strings"

// shellSpecials are the characters that make [Quote] quote a word.
const shellSpecials = " \t'\"$`\\*?[]{}()<>|&;#~!"

// Quote single-quotes s when it holds anything a shell would interpret.
// Inside single quotes POSIX shells take everything literally, so a quote is
// closed, escaped and reopened; fish instead escapes a quote and a backslash.
func Quote(fish bool, s string) string {
	if !strings.ContainsAny(s, shellSpecials) {
		return s
	}
	if fish {
		return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(s) + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// PathLine is the line that puts dir first on PATH.
func PathLine(fish bool, dir string) string {
	if fish {
		return "set -gx PATH " + Quote(true, dir) + " $PATH"
	}
	return "export PATH=" + Quote(false, dir) + `:"$PATH"`
}

// ExportLine is the line that exports name as value.
func ExportLine(fish bool, name, value string) string {
	if fish {
		return "set -gx " + name + " " + Quote(true, value)
	}
	return "export " + name + "=" + Quote(false, value)
}
