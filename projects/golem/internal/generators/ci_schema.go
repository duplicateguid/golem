package generators

import (
	"bufio"
	"bytes"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// CI-template schema versions (F7 / decision D3a). The generated CI workflow
// stamps its schema into the golem:keep marker as `# golem:keep ci-schema=N`
// so `update workspace` (T6) can recognise when an on-disk ci.yaml predates the
// current template and move it on. The schema is deliberately decoupled
// from the CLI version and the reusable workflow ref: it only tracks the SHAPE of the
// generated CI file.
const (
	// CISchemaLegacy is the sentinel returned for a CI file that carries no
	// readable `ci-schema` stamp: no keep marker, no stamp, a malformed stamp,
	// or a file that cannot be read. Such a file is never migrated.
	CISchemaLegacy = 0
	// CISchemaFat is the schema of the fat six-job orchestrator template.
	CISchemaFat = 1
	// CISchemaThinRunnerImage is the schema of the first thin template, which
	// called the old shared workflows and passed them runner-image-tag.
	CISchemaThinRunnerImage = 2
	// CISchemaThinPathsIgnore is the schema of the thin single-entry template
	// that calls Golem's own reusable workflow and passes it golem-version,
	// its triggers ignoring documentation paths.
	CISchemaThinPathsIgnore = 3
	// CISchemaThin is the schema of the current thin template, which starts on
	// every change and leaves skipping the build to golem-ci.yaml.
	CISchemaThin = 4
	// CurrentCISchema is the schema the current default `gol generate ci`
	// output carries. `update workspace` offers to replace a fat file, moves
	// the calls of a CISchemaThinRunnerImage file in place and offers to drop
	// the paths filter golem generated in an older thin file.
	CurrentCISchema = CISchemaThin
)

// CIEjectedToken is the marker-line token that records a CI workflow as ejected
// by `gol eject ci`. An ejected fat ci.yaml has the same shape as a
// legacy fat file, so shape alone cannot tell them apart. This token
// does, and the fat→thin migration recognizer leaves any file carrying it
// alone.
const CIEjectedToken = "ci-ejected"

// CIEjectedMarkerLine returns the first-line keep marker that `gol eject ci`
// stamps on its fat output. It records the fat shape (ci-schema=1) and the
// ejected ownership (CIEjectedToken). The fat eject template embeds this
// literal.
func CIEjectedMarkerLine() string {
	return GolemKeepMarker + " " + ciSchemaStamp(CISchemaFat) + " " + CIEjectedToken +
		" \u2014 you own this file; golem will not overwrite or migrate it"
}

// ciKeepLine returns the first golem:keep marker line within the first
// keepMarkerScanLines lines of content, trimmed, or "" when there is none.
func ciKeepLine(content []byte) string {
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for i := 0; i < keepMarkerScanLines && scanner.Scan(); i++ {
		if line := strings.TrimSpace(scanner.Text()); strings.HasPrefix(line, GolemKeepMarker) {
			return line
		}
	}
	return ""
}

// IsEjectedCIWorkflow reports whether content was written by `gol eject ci`:
// a golem:keep marker line within the first keepMarkerScanLines lines that
// contains CIEjectedToken as a whitespace-separated field. Only the token is
// matched, not the prose after it, so the prose can be reworded later without
// orphaning files that are already ejected.
func IsEjectedCIWorkflow(content []byte) bool {
	return slices.Contains(strings.Fields(ciKeepLine(content)), CIEjectedToken)
}

// ciSchemaMarkerRe matches a golem:keep marker line carrying a `ci-schema=N`
// stamp, capturing the integer N. It tolerates arbitrary whitespace after the
// marker prefix and any human-readable suffix following the stamp.
var ciSchemaMarkerRe = regexp.MustCompile(`^#\s*golem:keep\s+ci-schema=(\d+)\b`)

// ciSchemaStamp is the stamp a marker line records schema with.
func ciSchemaStamp(schema int) string {
	return "ci-schema=" + strconv.Itoa(schema)
}

// CISchemaMarkerLine returns the canonical first-line keep marker stamping the
// given CI schema, e.g. `# golem:keep ci-schema=3 — golem will not overwrite
// this file`. Templates embed this literal; ParseCISchema and ExtractCISchema
// read it back.
func CISchemaMarkerLine(schema int) string {
	return GolemKeepMarker + " " + ciSchemaStamp(schema) +
		" \u2014 golem will not overwrite this file"
}

// ParseCISchema parses the `ci-schema` stamp from a single marker line. It
// returns the parsed schema and true when the line is a golem:keep marker
// carrying a well-formed `ci-schema=N` stamp; otherwise it returns
// (CISchemaLegacy, false) — including for a keep marker with no stamp, a
// malformed stamp, or a non-keep line.
func ParseCISchema(line string) (int, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, GolemKeepMarker) {
		return CISchemaLegacy, false
	}
	m := ciSchemaMarkerRe.FindStringSubmatch(trimmed)
	if m == nil {
		return CISchemaLegacy, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return CISchemaLegacy, false
	}
	return n, true
}

// ExtractCISchema reads the `ci-schema` stamp from the golem:keep marker in the
// first few lines of the file at path. It returns the parsed schema when a
// well-formed stamp is present, and CISchemaLegacy (0) otherwise: for a
// keep-marked file with no or a malformed stamp, an unreadable path, or a file
// with no keep marker. It scans the same keepMarkerScanLines window as
// HasKeepMarker so the two agree on where the marker may appear.
func ExtractCISchema(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return CISchemaLegacy
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for i := 0; i < keepMarkerScanLines && scanner.Scan(); i++ {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, GolemKeepMarker) {
			continue
		}
		if schema, ok := ParseCISchema(line); ok {
			return schema
		}
		// Keep marker present but no valid ci-schema stamp: legacy.
		return CISchemaLegacy
	}
	return CISchemaLegacy
}
