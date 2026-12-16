package generators

const (
	labelTaskfileGen      = "Taskfile Generation"
	labelGitignoreUpdates = ".gitignore Updates"
	labelSonarProperties  = "SonarQube Properties"
)

// Preset defines a named collection of generators for the init wizard.
type Preset struct {
	// Name is the display label shown in the preset picker.
	Name string
	// Description is a one-line explanation shown below the label.
	Description string
	// Generators lists the generator Names included in this preset.
	// At runtime, generators not applicable (Detect == false) are silently removed.
	Generators []string
}

// Presets returns the built-in presets. The order here is the display order.
func Presets() []Preset {
	return []Preset{
		{
			Name:        "Full Pipeline",
			Description: "Everything: CI workflows, Docker/Helm builds, docs site, taskfile, and .gitignore",
			Generators: []string{
				"CI Orchestrator",
				"Build Projects",
				"Build Containers",
				"Build Helm Charts",
				"GitHub Pages Workflow",
				"Documentation",
				labelTaskfileGen,
				labelSonarProperties,
				labelGitignoreUpdates,
			},
		},
		{
			Name:        "CI/CD Pipeline",
			Description: "CI workflows, Docker/Helm builds, taskfile, and .gitignore — no docs",
			Generators: []string{
				"CI Orchestrator",
				"Build Projects",
				"Build Containers",
				"Build Helm Charts",
				labelTaskfileGen,
				labelSonarProperties,
				labelGitignoreUpdates,
			},
		},
		{
			Name:        "Local Dev Only",
			Description: "Taskfile with build tasks and .gitignore — no CI or docs",
			Generators: []string{
				labelTaskfileGen,
				labelGitignoreUpdates,
			},
		},
		{
			Name:        "Documentation Only",
			Description: "Docs scaffold (if missing) and GitHub Pages deploy workflow",
			Generators: []string{
				"GitHub Pages Workflow",
				"Documentation",
			},
		},
	}
}

// PresetStatus describes the configuration state of a preset relative to existing artifacts.
type PresetStatus int

const (
	// PresetNotConfigured means none of the preset's generators are already present.
	PresetNotConfigured PresetStatus = iota
	// PresetPartiallyConfigured means some generators are present.
	PresetPartiallyConfigured
	// PresetFullyConfigured means all generators are already present.
	PresetFullyConfigured
)

// Status checks how much of a preset is already configured, considering only
// generators that are applicable to this repo.
func (p Preset) Status(ctx *WizardContext, applicableSet map[string]bool) PresetStatus {
	total := 0
	configured := 0
	for _, name := range p.Generators {
		if !applicableSet[name] {
			continue // skip generators that don't apply to this repo
		}
		total++
		if ctx.Existing[name] {
			configured++
		}
	}
	if total == 0 {
		return PresetFullyConfigured // nothing to do
	}
	if configured == 0 {
		return PresetNotConfigured
	}
	if configured == total {
		return PresetFullyConfigured
	}
	return PresetPartiallyConfigured
}

// StatusLabel returns a human-readable suffix for the preset picker.
func (ps PresetStatus) Label() string {
	switch ps {
	case PresetFullyConfigured:
		return " ✓ already configured"
	case PresetPartiallyConfigured:
		return " ◐ partially configured"
	default:
		return ""
	}
}

// ApplicableGenerators returns only the generators from this preset that
// exist in the applicableSet.
func (p Preset) ApplicableGenerators(applicableSet map[string]bool) []string {
	var out []string
	for _, name := range p.Generators {
		if applicableSet[name] {
			out = append(out, name)
		}
	}
	return out
}

// ResolveDependencies takes a set of selected generator names and adds any
// missing dependencies (transitively) using the provided generator map.
// It returns the expanded set and a list of auto-included names with reasons.
func ResolveDependencies(selected map[string]bool, genByName map[string]Generator) (expanded map[string]bool, autoIncluded map[string]string) {
	expanded = make(map[string]bool)
	for k, v := range selected {
		expanded[k] = v
	}
	autoIncluded = make(map[string]string)

	changed := true
	for changed {
		changed = false
		for name := range expanded {
			gen, ok := genByName[name]
			if !ok {
				continue
			}
			for _, dep := range gen.Requires() {
				if !expanded[dep] {
					expanded[dep] = true
					autoIncluded[dep] = name
					changed = true
				}
			}
		}
	}
	return expanded, autoIncluded
}
