package install

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/profile"
)

// aquaSettings are the keys of aqua's settings file (aqua >= v2.64.0) that
// name files Golem edits.
type aquaSettings struct {
	GlobalConfig string `yaml:"global_config"`
	Policy       struct {
		Config string `yaml:"config"`
	} `yaml:"policy"`
}

// settingsNotes warns when aqua's settings file,
// ${XDG_CONFIG_HOME:-~/.config}/aquaproj-aqua/config.yaml, names a global config
// or policy other than the files Golem resolved. Golem does not take paths
// from that file — only from AQUA_GLOBAL_CONFIG and AQUA_POLICY_CONFIG, which
// every supported aqua reads and which take precedence over it — so such a
// user would otherwise have Golem edit files their aqua does not read. An
// unreadable or malformed settings file is aqua's to report, not Golem's.
func settingsNotes(getenv func(string) string, home, shell string, p globalcfg.Paths) []string {
	file, s, ok := readAquaSettings(getenv, home)
	if !ok {
		return nil
	}
	sh, known := profile.ShellFromEnv(shell)
	fish := known && sh == profile.Fish
	var notes []string
	if differs(s.GlobalConfig, p.GlobalConfig, p.GlobalFromEnv) {
		note := settingsNote(fish, file, "global_config", s.GlobalConfig, globalcfg.EnvGlobalConfig, p.GlobalConfig)
		if !p.PolicyFromEnv {
			note += "; the policy then moves beside that global config on the re-run"
		}
		notes = append(notes, note)
	}
	if differs(s.Policy.Config, p.Policy, p.PolicyFromEnv) {
		notes = append(notes, settingsNote(fish, file, "policy.config", s.Policy.Config, globalcfg.EnvPolicyConfig, p.Policy))
	}
	return notes
}

// SettingsConflicts reports which of the global config and the policy the
// settings file names differently from the file Golem resolved. Those get a
// note offering the settings file's value, so the shell setup must not also
// tell the user to export Golem's.
func SettingsConflicts(getenv func(string) string, home string, p globalcfg.Paths) (global, policy bool) {
	_, s, ok := readAquaSettings(getenv, home)
	if !ok {
		return false, false
	}
	g := differs(s.GlobalConfig, p.GlobalConfig, p.GlobalFromEnv)
	// A derived policy sits beside the global config, so it is wrong too.
	return g, differs(s.Policy.Config, p.Policy, p.PolicyFromEnv) || (g && !p.PolicyFromEnv)
}

func readAquaSettings(getenv func(string) string, home string) (string, aquaSettings, bool) {
	var s aquaSettings
	base := strings.TrimSpace(getenv(globalcfg.EnvXDGConfigHome))
	if base == "" {
		if home == "" {
			return "", s, false
		}
		base = filepath.Join(home, ".config")
	}
	file := filepath.Join(base, "aquaproj-aqua", "config.yaml")
	raw, err := os.ReadFile(file)
	if err != nil || yaml.Unmarshal(raw, &s) != nil {
		return "", aquaSettings{}, false
	}
	return file, s, true
}

// differs reports whether a settings-file path matters and is not the file
// Golem resolved: the environment variable overrides the settings file.
func differs(setting, resolved string, fromEnv bool) bool {
	return setting != "" && !fromEnv && filepath.Clean(setting) != filepath.Clean(resolved)
}

// settingsNote offers the shell line that keeps the settings file's value,
// quoted for the user's shell so a path with spaces or quotes survives.
func settingsNote(fish bool, file, key, value, envName, resolved string) string {
	return "aqua's settings file " + file + " sets " + key + " to " + value +
		", which golem does not read: it used " + resolved +
		"; to keep using your file, run " + profile.ExportLine(fish, envName, value) + " and re-run gol tools install"
}
