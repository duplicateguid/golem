// Package status joins what core observes (`gol preflight --json`) with the
// plugin's toolchain manifest, per manifest package. Core owns the probes: the plugin
// never runs a tool to learn its version, so the two cannot disagree.
package status

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// SupportedSchemaVersion is the `gol preflight --json` schemaVersion this
// plugin understands.
const SupportedSchemaVersion = 1

// GolemBinEnv names the running golem binary; core exports it to plugins.
const GolemBinEnv = "GOLEM_BIN"

// CoreReport is core's `gol preflight --json` document (schemaVersion 1).
type CoreReport struct {
	SchemaVersion int        `json:"schemaVersion"`
	CLIVersion    string     `json:"cliVersion"`
	Platform      string     `json:"platform"`
	CI            bool       `json:"ci"`
	Tools         []CoreTool `json:"tools"`
}

// CoreTool is one required tool in a [CoreReport].
type CoreTool struct {
	Binary string `json:"binary"`
	Path   string `json:"path"`
	Found  string `json:"found"`
	Range  string `json:"range"`
	Min    string `json:"min"`
	// Below is deprecated: core reports tools Min-only, and "" means
	// unbounded above.
	Below      string   `json:"below"`
	Private    bool     `json:"private"`
	Operations []string `json:"operations"`
	Verdict    string   `json:"verdict"`
	Error      string   `json:"error"`
	Hint       string   `json:"hint"`
	OtherPaths []string `json:"otherPaths"`
}

// Tool returns the entry for binary.
func (r CoreReport) Tool(binary string) (CoreTool, bool) {
	for _, t := range r.Tools {
		if t.Binary == binary {
			return t, true
		}
	}
	return CoreTool{}, false
}

// ErrSchema reports a core document this plugin cannot read.
var ErrSchema = errors.New("unsupported `gol preflight --json` schema")

// GolemBinary is the golem to ask: $GOLEM_BIN, else golem on PATH.
func GolemBinary(env sys.Env) string {
	if v := env.Getenv(GolemBinEnv); v != "" {
		return v
	}
	if p, err := env.LookPath("gol"); err == nil {
		return p
	}
	return "gol"
}

// LoadCoreReport runs `<golem> preflight --json` and parses stdout. The exit
// status mirrors text mode and is non-zero whenever a tool needs attention, so
// stdout is parsed regardless; the run error matters only when stdout holds no
// document.
func LoadCoreReport(ctx context.Context, run sys.Runner, golemBin string) (CoreReport, error) {
	var stdout, stderr bytes.Buffer
	runErr := run.Run(ctx, sys.Command{
		Name:   golemBin,
		Args:   []string{"preflight", "--json"},
		Stdout: &stdout,
		Stderr: &stderr,
	})
	return ParseCoreReport(stdout.Bytes(), runErr, stderr.String())
}

// ParseCoreReport decodes a `preflight --json` stdout. runErr and stderr only
// enrich the error when stdout is not a document.
func ParseCoreReport(stdout []byte, runErr error, stderr string) (CoreReport, error) {
	var r CoreReport
	if len(bytes.TrimSpace(stdout)) == 0 {
		if runErr == nil {
			return r, errors.New("`gol preflight --json` printed nothing")
		}
		return r, fmt.Errorf("`gol preflight --json` failed (is gol out of date?): %w%s", runErr, stderrSuffix(stderr))
	}
	if err := json.Unmarshal(stdout, &r); err != nil {
		return CoreReport{}, fmt.Errorf("parse `gol preflight --json` (is gol out of date?): %w%s", err, stderrSuffix(stderr))
	}
	if r.SchemaVersion != SupportedSchemaVersion {
		return r, fmt.Errorf("%w: schemaVersion %d, this plugin reads %d — update the plugin (gol plugin update tools)",
			ErrSchema, r.SchemaVersion, SupportedSchemaVersion)
	}
	return r, nil
}

// stderrSuffix picks the first informative stderr line: fang boxes errors
// under an "ERROR" banner and appends a "Try --help" footer, neither of which
// says anything.
func stderrSuffix(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.EqualFold(l, "error") || strings.HasPrefix(l, "Try --help") {
			continue
		}
		return " (" + l + ")"
	}
	return ""
}

// Verdict is core's verdict for a required tool.
type Verdict int

// Verdicts. VerdictUnknown means core did not judge the tool: it does not check
// it, or core's report was unavailable.
const (
	VerdictUnknown Verdict = iota
	VerdictInRange
	VerdictOutOfRange
	VerdictMissing
	VerdictUnrecognized
	VerdictUnverifiable
)

// ParseVerdict maps core's spelling onto a [Verdict].
func ParseVerdict(s string) Verdict {
	switch s {
	case "in-range":
		return VerdictInRange
	case "out-of-range":
		return VerdictOutOfRange
	case "missing":
		return VerdictMissing
	case "unrecognized":
		return VerdictUnrecognized
	case "unverifiable":
		return VerdictUnverifiable
	default:
		return VerdictUnknown
	}
}

// String returns core's spelling, or "unknown".
func (v Verdict) String() string {
	switch v {
	case VerdictUnknown:
		return "unknown"
	case VerdictInRange:
		return "in-range"
	case VerdictOutOfRange:
		return "out-of-range"
	case VerdictMissing:
		return "missing"
	case VerdictUnrecognized:
		return "unrecognized"
	case VerdictUnverifiable:
		return "unverifiable"
	default:
		return fmt.Sprintf("verdict(%d)", int(v))
	}
}

// Problem reports whether the verdict needs an install to fix.
func (v Verdict) Problem() bool {
	switch v {
	case VerdictOutOfRange, VerdictMissing, VerdictUnrecognized:
		return true
	case VerdictUnknown, VerdictInRange, VerdictUnverifiable:
		return false
	default:
		return false
	}
}

// ToolStatus is one manifest package's state.
type ToolStatus struct {
	Package manifest.Package
	// Target is the manifest pin, normalized ("1.2.0"); "" for a tool the
	// plugin does not install (a gated stub, or check-only docker).
	Target string
	// Verdict is core's verdict; VerdictUnknown for tools core does not check.
	Verdict Verdict
	// Found is the version core observed on PATH.
	Found string
	// Path is where the tool resolves on PATH, per core or a PATH lookup.
	Path string
	// Range is core's supported range, for required tools.
	Range string
}

// Installed is the installed version core observed, else "".
func (s ToolStatus) Installed() string { return s.Found }

// NeedsInstall reports whether the wizard should preselect the tool: an
// installable tool core reports missing, too old or unrecognized, or one
// core could not judge. An [ToolStatus.Optional] tool is preselected only when
// there is no copy of it on PATH. Check-only tools (docker) never need an
// install.
func (s ToolStatus) NeedsInstall() bool {
	switch {
	case !s.Package.Installable:
		return false
	case s.Optional():
		return s.Path == ""
	case s.Verdict == VerdictUnknown:
		return true
	default:
		return s.Verdict.Problem()
	}
}

// Optional reports that golem does not require the tool: the manifest tags it
// optional and core gave no verdict on it. A core that still checks it wins.
func (s ToolStatus) Optional() bool {
	return s.Package.Tier == manifest.TierOptional && s.Verdict == VerdictUnknown
}

// Label is the short state shown in lists and the wizard.
func (s ToolStatus) Label() string {
	if s.Package.Gated() {
		return "unavailable"
	}
	if s.Verdict != VerdictUnknown {
		return verdictLabel(s.Verdict)
	}
	if s.Path != "" {
		return "on PATH (unmanaged)"
	}
	return "not installed"
}

func verdictLabel(v Verdict) string {
	switch v {
	case VerdictInRange:
		return "ok"
	case VerdictOutOfRange:
		return "below minimum"
	case VerdictMissing:
		return "missing"
	case VerdictUnrecognized:
		return "unrecognized"
	case VerdictUnverifiable:
		return "unverifiable"
	case VerdictUnknown:
		return "unknown"
	default:
		return v.String()
	}
}

// Collect builds one status per manifest package, in manifest order. core may
// be nil when core's report is unavailable.
func Collect(m manifest.Manifest, core *CoreReport, env sys.Env) []ToolStatus {
	out := make([]ToolStatus, 0, len(m.Packages))
	for _, p := range m.Packages {
		out = append(out, collectOne(p, core, env))
	}
	return out
}

func collectOne(p manifest.Package, core *CoreReport, env sys.Env) ToolStatus {
	s := ToolStatus{Package: p}
	if p.Installable {
		s.Target = semver.Normalize(p.Version)
	}
	if ct, ok := coreTool(core, p); ok {
		s.Verdict = ParseVerdict(ct.Verdict)
		s.Found = ct.Found
		s.Path = ct.Path
		s.Range = ct.Range
		return s
	}
	if path, err := env.LookPath(p.Binary); err == nil {
		s.Path = path
	}
	return s
}

func coreTool(core *CoreReport, p manifest.Package) (CoreTool, bool) {
	if core == nil {
		return CoreTool{}, false
	}
	return core.Tool(p.Binary)
}
