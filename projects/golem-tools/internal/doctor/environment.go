package doctor

import (
	"fmt"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
)

func aquaFindings(a AquaFacts) []Finding {
	switch {
	case a.Binary == "":
		return []Finding{{Severity: Warning, Message: "aqua was not found on PATH or in its standard root",
			Fix: installCmd + " # installs aqua and adds the tools to its global config"}}
	case a.Err != nil:
		return []Finding{{Severity: Warning, Message: fmt.Sprintf("aqua at %s: %v", a.Binary, a.Err)}}
	}
	cmp, err := semver.Compare(a.Version, a.Min)
	switch {
	case err != nil:
		return []Finding{{Severity: Warning, Message: fmt.Sprintf("cannot compare aqua %s with %s: %v", a.Version, a.Min, err)}}
	case cmp < 0:
		return []Finding{{Severity: Problem,
			Message: fmt.Sprintf("aqua %s at %s is older than %s, the oldest gol tools supports", a.Version, a.Binary, a.Min),
			Fix:     "aqua update-aqua"}}
	default:
		return nil
	}
}

func configFindings(in Input) []Finding {
	switch {
	case in.PathsErr != nil:
		return []Finding{{Severity: Problem, Message: "cannot locate the aqua global config: " + in.PathsErr.Error()}}
	case in.Config.ConfigErr != nil:
		return []Finding{{Severity: Problem, Message: "cannot read the aqua global config: " + in.Config.ConfigErr.Error()}}
	case !in.Config.ConfigExists:
		return []Finding{{Severity: Warning, Message: "the aqua global config " + in.Paths.GlobalConfig + " does not exist", Fix: installCmd}}
	}
	var out []Finding
	if f, ok := missingPackages(in); ok {
		out = append(out, f)
	}
	for _, f := range []struct {
		exists     bool
		what, path string
	}{
		{in.Config.RegistryExists, "the Golem registry", in.Paths.Registry},
		{in.Config.PolicyExists, "the aqua policy", in.Paths.Policy},
	} {
		if !f.exists {
			out = append(out, Finding{Severity: Warning, Message: f.what + " " + f.path + " does not exist", Fix: installCmd})
		}
	}
	return out
}

// missingPackages reports installable tools that golem requires, that the
// global config does not list and that no copy on PATH satisfies. An optional
// tool is never reported.
func missingPackages(in Input) (Finding, bool) {
	var missing []string
	for _, s := range in.Statuses {
		if s.Package.Installable && !s.Optional() && !in.Config.Packages[s.Package.Name] && !onPath(s) {
			missing = append(missing, s.Package.Binary)
		}
	}
	if len(missing) == 0 {
		return Finding{}, false
	}
	return Finding{Severity: Warning,
		Message: fmt.Sprintf("%s does not list %s, and no copy on PATH meets golem's minimum", in.Paths.GlobalConfig, strings.Join(missing, ", ")),
		Fix:     installFix + strings.Join(missing, " ")}, true
}

// onPath reports whether a copy on PATH satisfies golem: core says so, or
// core did not judge the tool and one resolves, as install itself assumes.
func onPath(s status.ToolStatus) bool {
	return s.Verdict == status.VerdictInRange || (s.Verdict == status.VerdictUnknown && s.Path != "")
}

func shellFindings(s install.ShellSetup) []Finding {
	if !s.Needed() {
		return nil
	}
	file := s.File
	if file == "" {
		file = "your shell's startup file"
	}
	return []Finding{{Severity: Warning,
		Message: "your shell does not yet find aqua's tools and global config; golem never adds entries to shell files",
		Fix:     "add to " + file + ", then open a new shell:\n      " + strings.Join(s.Lines, "\n      ")}}
}
