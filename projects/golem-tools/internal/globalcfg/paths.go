package globalcfg

import (
	"errors"
	"path/filepath"
	"strings"
)

// Environment variables and file names that locate aqua's global config.
const (
	// EnvGlobalConfig is aqua's list of global config files.
	EnvGlobalConfig = "AQUA_GLOBAL_CONFIG"
	// EnvPolicyConfig is aqua's list of policy files.
	EnvPolicyConfig = "AQUA_POLICY_CONFIG"
	// EnvXDGConfigHome is the XDG base directory for user configuration.
	EnvXDGConfigHome = "XDG_CONFIG_HOME"

	// GlobalConfigFile is the default global config file name.
	GlobalConfigFile = "aqua.yaml"
	// PolicyFile is the default policy file name, beside the global config.
	PolicyFile = "aqua-policy.yaml"
	// RegistryFile is the Golem-owned local registry, beside the global
	// config. The Golem registry entries name it by this relative path.
	RegistryFile = "golem-registry.yaml"

	aquaConfigDir = "aquaproj-aqua"
	dotConfigDir  = ".config"
)

// ErrNoHome is returned when neither XDG_CONFIG_HOME nor a home directory is
// available to place the default global config.
var ErrNoHome = errors.New("cannot locate the aqua global config: AQUA_GLOBAL_CONFIG, XDG_CONFIG_HOME and the home directory are all unset")

// Paths are the files [Apply] reads and writes.
type Paths struct {
	// GlobalConfig is the aqua global config to merge into.
	GlobalConfig string
	// Policy is the aqua policy file to merge into or create.
	Policy string
	// Registry is the Golem-owned registry file, rewritten every run.
	Registry string
	// GlobalFromEnv reports that GlobalConfig came from AQUA_GLOBAL_CONFIG.
	GlobalFromEnv bool
	// PolicyFromEnv reports that Policy came from AQUA_POLICY_CONFIG; when
	// false the caller must export AQUA_POLICY_CONFIG for aqua to read it.
	PolicyFromEnv bool
}

// ResolvePaths locates the files from an injected environment lookup and home
// directory, so callers (and tests) never depend on the ambient environment.
//
// The global config is the first non-empty AQUA_GLOBAL_CONFIG entry, else
// ${XDG_CONFIG_HOME:-$HOME/.config}/aquaproj-aqua/aqua.yaml. The policy is the
// first non-empty AQUA_POLICY_CONFIG entry, else aqua-policy.yaml beside the
// global config. The registry file always sits beside the global config.
func ResolvePaths(getenv func(string) string, home string) (Paths, error) {
	var p Paths
	if cfg := firstEntry(getenv(EnvGlobalConfig)); cfg != "" {
		p.GlobalConfig, p.GlobalFromEnv = cfg, true
	} else {
		base, err := configHome(getenv, home)
		if err != nil {
			return Paths{}, err
		}
		p.GlobalConfig = filepath.Join(base, aquaConfigDir, GlobalConfigFile)
	}
	dir := filepath.Dir(p.GlobalConfig)
	p.Registry = filepath.Join(dir, RegistryFile)
	if pol := firstEntry(getenv(EnvPolicyConfig)); pol != "" {
		p.Policy, p.PolicyFromEnv = pol, true
	} else {
		p.Policy = filepath.Join(dir, PolicyFile)
	}
	return p, nil
}

func configHome(getenv func(string) string, home string) (string, error) {
	if xdg := strings.TrimSpace(getenv(EnvXDGConfigHome)); xdg != "" {
		return filepath.Clean(xdg), nil
	}
	if strings.TrimSpace(home) == "" {
		return "", ErrNoHome
	}
	return filepath.Join(home, dotConfigDir), nil
}

// firstEntry returns the first non-empty entry of a path list, cleaned.
func firstEntry(list string) string {
	for _, entry := range filepath.SplitList(list) {
		if e := strings.TrimSpace(entry); e != "" {
			return filepath.Clean(e)
		}
	}
	return ""
}
