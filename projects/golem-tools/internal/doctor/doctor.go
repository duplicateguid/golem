// Package doctor diagnoses the tools setup: required tools core reports as
// missing or below their minimum, version skew between the plugin's pins and
// the running core's minimums, the user's aqua and its global config, and the
// shell environment. It is read-only.
package doctor

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// Severity grades a finding.
type Severity int

// Severities. Only [Problem] makes doctor exit non-zero.
const (
	Info Severity = iota
	Warning
	Problem
)

// String is the severity's name.
func (s Severity) String() string {
	switch s {
	case Info:
		return "info"
	case Warning:
		return "warning"
	case Problem:
		return "problem"
	default:
		return fmt.Sprintf("severity(%d)", int(s))
	}
}

// Finding is one diagnosis.
type Finding struct {
	Severity Severity
	Message  string
	// Fix is a copy-pasteable remedy, or "".
	Fix string
}

// AquaFacts is what was learned about the user's aqua.
type AquaFacts struct {
	// Binary is the aqua found, "" when there is none.
	Binary string
	// Version is `aqua -v`, "" when it could not be read.
	Version string
	// Min is the oldest aqua gol tools accepts, "vX.Y.Z".
	Min string
	// Err is why the version could not be read.
	Err error
}

// Input is everything doctor looks at; it does no I/O itself.
type Input struct {
	Manifest manifest.Manifest
	// Core is core's report; nil when CoreErr is set.
	Core     *status.CoreReport
	CoreErr  error
	Statuses []status.ToolStatus
	Aqua     AquaFacts
	// Paths are the resolved global config files; PathsErr is set when they
	// cannot be resolved.
	Paths    globalcfg.Paths
	PathsErr error
	// Config is what is on disk at Paths.
	Config globalcfg.Inspection
	// Shell is what the current environment still lacks for aqua.
	Shell install.ShellSetup
}

// installCmd installs every installable tool.
const installCmd = "gol tools install"

// installFix prefixes the remedy for tools that need (re)installing.
const installFix = installCmd + " "

// externalToolFix is the remedy for a check-only tool (docker): golem never
// installs it.
const externalToolFix = manifest.ExternalInstallHint

// pluginUpdateFix is the remedy for a plugin older than core.
const pluginUpdateFix = "gol plugin update tools"

// Diagnose returns every finding, most severe first.
func Diagnose(in Input) []Finding {
	var out []Finding
	out = append(out, coreFindings(in)...)
	out = append(out, toolFindings(in.Statuses)...)
	out = append(out, skewFindings(in.Manifest, in.Core)...)
	out = append(out, aquaFindings(in.Aqua)...)
	out = append(out, configFindings(in)...)
	out = append(out, shellFindings(in.Shell)...)
	slices.SortStableFunc(out, func(a, b Finding) int { return int(b.Severity) - int(a.Severity) })
	return out
}

// Healthy reports whether no finding is a [Problem].
func Healthy(findings []Finding) bool {
	return !slices.ContainsFunc(findings, func(f Finding) bool { return f.Severity == Problem })
}

func coreFindings(in Input) []Finding {
	if in.CoreErr == nil {
		return nil
	}
	f := Finding{Severity: Problem, Message: "cannot read core's tool report: " + in.CoreErr.Error()}
	if errors.Is(in.CoreErr, status.ErrSchema) {
		f.Fix = pluginUpdateFix
	} else {
		f.Fix = "gol update  # the tools plugin needs `gol preflight --json`"
	}
	return []Finding{f}
}

func toolFindings(statuses []status.ToolStatus) []Finding {
	var out []Finding
	var fix []string
	for _, s := range statuses {
		if f, ok := verdictFinding(s); ok {
			out = append(out, f)
			if f.Severity == Problem && s.Package.Installable {
				fix = append(fix, s.Package.Binary)
			}
		}
	}
	if len(fix) > 1 {
		out = append(out, Finding{Severity: Problem, Message: "fix every required tool at once",
			Fix: installFix + strings.Join(fix, " ")})
	}
	return out
}

func verdictFinding(s status.ToolStatus) (Finding, bool) {
	bin := s.Package.Binary
	fix := installFix + bin
	if !s.Package.Installable {
		fix = externalToolFix
	}
	switch s.Verdict {
	case status.VerdictMissing:
		return Finding{Severity: Problem, Message: fmt.Sprintf("%s is missing (core supports %s)", bin, s.Range), Fix: fix}, true
	case status.VerdictOutOfRange:
		return Finding{Severity: Problem, Message: fmt.Sprintf("%s %s at %s is below core's minimum (%s)", bin, s.Found, s.Path, s.Range), Fix: fix}, true
	case status.VerdictUnrecognized:
		return Finding{Severity: Problem, Message: fmt.Sprintf("%s at %s reports a version core does not recognize", bin, s.Path), Fix: fix}, true
	case status.VerdictUnverifiable:
		return Finding{Severity: Warning, Message: fmt.Sprintf("%s at %s: core could not verify its version", bin, s.Path)}, true
	case status.VerdictUnknown, status.VerdictInRange:
		return Finding{}, false
	default:
		return Finding{}, false
	}
}

// skewFindings compares the plugin's manifest with the running core: a tool
// the plugin tags required that core no longer checks, a tool core requires
// that the plugin cannot install, and a pin below core's minimum.
func skewFindings(m manifest.Manifest, core *status.CoreReport) []Finding {
	if core == nil {
		return nil
	}
	var out []Finding
	for _, p := range m.InTier(manifest.TierRequired) {
		if _, ok := core.Tool(p.Binary); !ok {
			out = append(out, Finding{Severity: Warning, Message: fmt.Sprintf(
				"version skew: this plugin installs %s as required, but golem %s does not check it", p.Binary, core.CLIVersion)})
		}
	}
	for _, ct := range core.Tools {
		if f, bad := coreToolSkew(m, ct, core.CLIVersion); bad {
			out = append(out, f)
		}
	}
	return out
}

// coreToolSkew reports a tool core checks that the plugin cannot install or
// pins too old. The tool may be in either tier: an older core still checks
// tools this manifest tags optional.
func coreToolSkew(m manifest.Manifest, ct status.CoreTool, cliVersion string) (Finding, bool) {
	p, ok := m.Lookup(ct.Binary)
	switch {
	case !ok:
		return Finding{Severity: Problem, Message: fmt.Sprintf(
			"version skew: golem %s requires %s (%s), which this plugin version cannot install", cliVersion, ct.Binary, ct.Range),
			Fix: pluginUpdateFix}, true
	case !p.Installable:
		return Finding{}, false
	default:
		return pinFinding(p, ct, cliVersion)
	}
}

func pinFinding(p manifest.Package, ct status.CoreTool, cliVersion string) (Finding, bool) {
	ok, err := semver.InRange(p.Version, ct.Min, "")
	switch {
	case err != nil:
		return Finding{Severity: Warning, Message: fmt.Sprintf("cannot compare the %s pin %s with core's minimum %s: %v", p.Binary, p.Version, ct.Min, err)}, true
	case !ok:
		return Finding{Severity: Problem, Message: fmt.Sprintf(
			"version skew: this plugin pins %s %s, below golem %s's minimum (%s) — installing it will not satisfy core",
			p.Binary, semver.Normalize(p.Version), cliVersion, ct.Range),
			Fix: pluginUpdateFix + "  # or align core: gol update"}, true
	default:
		return Finding{}, false
	}
}
