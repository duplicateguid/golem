package install

import (
	"errors"
	"fmt"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// Selection is what the user asked to install.
type Selection struct {
	// Names are binaries ("gh") or package names ("cli/cli"). No names selects
	// every installable package.
	Names []string
}

// Plan is the ordered, de-duplicated set of packages to install.
type Plan struct {
	Packages []manifest.Package
}

// Binaries lists the plan's primary commands, in plan order.
func (p Plan) Binaries() []string {
	out := make([]string, 0, len(p.Packages))
	for _, pkg := range p.Packages {
		out = append(out, pkg.Binary)
	}
	return out
}

// Private lists the plan's token-gated packages.
func (p Plan) Private() []manifest.Package {
	var out []manifest.Package
	for _, pkg := range p.Packages {
		if pkg.Private() {
			out = append(out, pkg)
		}
	}
	return out
}

// ErrEmptySelection is returned by [Engine.Install] for a plan holding nothing.
var ErrEmptySelection = errors.New("nothing to install: the plan holds no packages")

// ResolvePlan turns a selection into a plan in manifest order; an empty
// selection plans every installable package. Unknown names, gated stubs and
// check-only tools (docker) are errors naming every offender, so a typo never
// installs a partial set silently.
func ResolvePlan(m manifest.Manifest, sel Selection) (Plan, error) {
	if len(sel.Names) == 0 {
		return Plan{Packages: m.Installable()}, nil
	}
	chosen := map[string]bool{}
	var problems []string
	for _, name := range sel.Names {
		p, ok := m.Lookup(name)
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("unknown tool %q", name))
		case p.Gated():
			problems = append(problems, fmt.Sprintf("%s has no installable release yet", p.Binary))
		case !p.Installable:
			problems = append(problems, fmt.Sprintf("%s is check-only: golem never installs it, so install it yourself (Docker Engine or Docker Desktop)", p.Binary))
		default:
			chosen[p.Name] = true
		}
	}
	if len(problems) > 0 {
		return Plan{}, fmt.Errorf("%s (installable tools: %s)", strings.Join(problems, "; "), strings.Join(installable(m), ", "))
	}
	var plan Plan
	for _, p := range m.Installable() {
		if chosen[p.Name] {
			plan.Packages = append(plan.Packages, p)
		}
	}
	return plan, nil
}

func installable(m manifest.Manifest) []string {
	var out []string
	for _, p := range m.Installable() {
		out = append(out, p.Binary)
	}
	return out
}
