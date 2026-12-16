package preflight

import (
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// report_json.go is the `gol preflight --json` machine contract. The
// `tools` plugin reads it through $GOLEM_BIN so it never re-implements a probe:
// there is one probe implementation, and the plugin and core cannot disagree.
//
// Compatibility: fields may be ADDED without bumping [JSONSchemaVersion];
// renaming, removing or retyping a field, or changing a verdict spelling, bumps
// it. Documented in docs/content/docs/cli-reference/preflight.md.

// JSONSchemaVersion is the version of the [JSONReport] shape.
const JSONSchemaVersion = 1

// JSONReport is the document `gol preflight --json` prints.
type JSONReport struct {
	SchemaVersion int `json:"schemaVersion"`
	// CLIVersion is the running gol version.
	CLIVersion string `json:"cliVersion"`
	// Platform is GOOS/GOARCH, e.g. "linux/amd64".
	Platform string `json:"platform"`
	// CI reports whether the CI policy applied (CI=true), which also selects
	// the hint's runner-image line.
	CI bool `json:"ci"`
	// Tools has one entry per required tool, in table order.
	Tools []JSONTool `json:"tools"`
}

// JSONTool is one required tool in a [JSONReport].
type JSONTool struct {
	// Binary is the executable looked up on PATH.
	Binary string `json:"binary"`
	// Path is the copy that resolves on PATH, or "" when missing.
	Path string `json:"path"`
	// Found is the version the binary reported, or "" when none was observed.
	Found string `json:"found"`
	// Range is the supported range, ">=<min>": there is no upper bound.
	Range string `json:"range"`
	// Min is the lowest supported version, inclusive.
	Min string `json:"min"`
	// Below is DEPRECATED and always "": tools no longer have an upper bound.
	// The key is kept so schemaVersion 1 consumers keep parsing; it is removed
	// in 6.0.
	Below string `json:"below"`
	// Private reports whether a manual download needs a GitHub token.
	Private bool `json:"private"`
	// Operations are the units of work the tool is required for.
	Operations []string `json:"operations"`
	// Verdict is in-range, out-of-range, missing, unrecognized or unverifiable.
	Verdict string `json:"verdict"`
	// Error is the probe error for unrecognized/unverifiable, else "".
	Error string `json:"error"`
	// Hint is the shared remediation, or "" when nothing needs doing.
	Hint string `json:"hint"`
	// OtherPaths are other copies on PATH shadowed by Path. Never null.
	OtherPaths []string `json:"otherPaths"`
}

// NewJSONReport projects a [Report] onto the machine contract.
func NewJSONReport(r Report, cliVersion string, opts toolreq.HintOptions) JSONReport {
	doc := JSONReport{
		SchemaVersion: JSONSchemaVersion,
		CLIVersion:    cliVersion,
		Platform:      opts.Platform.OS + "/" + opts.Platform.Arch,
		CI:            opts.CI,
		Tools:         make([]JSONTool, 0, len(r.Tools)),
	}
	for _, t := range r.Tools {
		doc.Tools = append(doc.Tools, newJSONTool(t, opts))
	}
	return doc
}

func newJSONTool(t ToolStatus, opts toolreq.HintOptions) JSONTool {
	req := t.Requirement
	ops := make([]string, 0, len(req.Operations))
	for _, op := range req.Operations {
		ops = append(ops, op.String())
	}
	errText := ""
	if t.VersionErr != nil {
		errText = t.VersionErr.Error()
	}
	others := t.OtherPaths
	if others == nil {
		others = []string{}
	}
	return JSONTool{
		Binary:     t.Name,
		Path:       t.ResolvedPath,
		Found:      t.ResolvedVersion,
		Range:      req.Range(),
		Min:        req.Min,
		Below:      "",
		Private:    req.Private,
		Operations: ops,
		Verdict:    t.Verdict.String(),
		Error:      errText,
		Hint:       t.Hint(opts),
		OtherPaths: others,
	}
}
