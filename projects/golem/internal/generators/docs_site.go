package generators

// This file reads the state of a repository that golem's docs scaffold depends
// on: which theme its Hugo site imports, and whether it already configures mise.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

// arcaneDocsModule is the Hugo module of the theme golem's docs sites import.
const arcaneDocsModule = "udit.ca/arcane-docs"

// miseTomlFile is the repo-relative mise configuration golem writes.
const miseTomlFile = "mise.toml"

// toolVersionsFile is the asdf-style tool list mise also reads. A mise.toml
// beside it takes precedence, and it has no [tools] table to add to.
const toolVersionsFile = ".tool-versions"

// miseConfigFiles are the files mise reads a repository's tools from.
var miseConfigFiles = []string{
	miseTomlFile,
	".mise.toml",
	"mise/config.toml",
	".mise/config.toml",
	".config/mise.toml",
	".config/mise/config.toml",
	toolVersionsFile,
}

// otherHugoConfigs are the site configurations Hugo reads besides hugo.toml,
// relative to the site's directory.
var otherHugoConfigs = []string{
	"hugo.yaml", "hugo.yml", "hugo.json",
	"config.toml", "config.yaml", "config.yml", "config.json",
}

// hugoConfigDir holds the site configuration of a site that splits it in files.
const hugoConfigDir = "config/_default"

// hasOtherHugoConfig reports whether the site in docsDir is configured by
// anything but hugo.toml.
func hasOtherHugoConfig(docsDir string) bool {
	if DirExists(filepath.Join(docsDir, filepath.FromSlash(hugoConfigDir))) {
		return true
	}
	return slices.ContainsFunc(otherHugoConfigs, func(name string) bool {
		return FileExists(filepath.Join(docsDir, name))
	})
}

// hugoConfigPaths returns every file that may configure the site in docsDir.
func hugoConfigPaths(docsDir string) []string {
	var paths []string
	for _, name := range append([]string{hugoTomlFile}, otherHugoConfigs...) {
		paths = append(paths, filepath.Join(docsDir, name))
	}
	// A directory that cannot be listed contributes no file.
	split, _ := filepath.Glob(filepath.Join(docsDir, filepath.FromSlash(hugoConfigDir), "*"))
	return append(paths, split...)
}

// importsArcaneDocs reports whether the site in docsDir imports the arcane-docs
// theme. A configuration that cannot be read or parsed imports nothing.
func importsArcaneDocs(docsDir string) bool {
	return slices.ContainsFunc(hugoConfigPaths(docsDir), func(path string) bool {
		config := readHugoConfig(path)
		return namesTheme(config, arcaneDocsModule) || importsModule(config, arcaneDocsModule)
	})
}

// readHugoConfig parses the Hugo configuration file at path by its extension,
// returning nil for a file that is missing or not parseable.
func readHugoConfig(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	config := map[string]any{}
	if filepath.Ext(path) == ".toml" {
		err = toml.Unmarshal(data, &config)
	} else {
		// JSON is a subset of YAML.
		err = yaml.Unmarshal(data, &config)
	}
	if err != nil {
		return nil
	}
	return config
}

// namesTheme reports whether the top-level "theme" key of config, a name or a
// list of names, is module. Hugo imports such a theme as a module.
func namesTheme(config map[string]any, module string) bool {
	for key, value := range config {
		if !strings.EqualFold(key, "theme") {
			continue
		}
		if themes, ok := value.([]any); ok {
			if slices.Contains(themes, any(module)) {
				return true
			}
		} else if value == module {
			return true
		}
	}
	return false
}

// importsModule reports whether any "imports" list in config names module. Hugo
// reads configuration keys without regard to case.
func importsModule(config map[string]any, module string) bool {
	for key, value := range config {
		if strings.EqualFold(key, "imports") && listsPath(value, module) {
			return true
		}
		if nested, ok := value.(map[string]any); ok && importsModule(nested, module) {
			return true
		}
	}
	return false
}

// listsPath reports whether value is a list of imports of which one has the path
// module.
func listsPath(value any, module string) bool {
	imports, ok := value.([]any)
	if !ok {
		return false
	}
	return slices.ContainsFunc(imports, func(item any) bool {
		fields, ok := item.(map[string]any)
		if !ok {
			return false
		}
		for key, path := range fields {
			if strings.EqualFold(key, "path") && path == module {
				return true
			}
		}
		return false
	})
}

// miseConfig returns the repo-relative mise configuration of the repository at
// root, or "" when it has none.
func miseConfig(root string) string {
	if root == "" {
		return ""
	}
	for _, rel := range miseConfigFiles {
		if FileExists(filepath.Join(root, filepath.FromSlash(rel))) {
			return rel
		}
	}
	return ""
}

// miseTools returns the [tools] lines of the docs site's toolchain.
func miseTools() []string {
	goVer := strings.TrimPrefix(targetGoVersionFn(), "go")
	return []string{
		`go = "` + goVer + `"`,
		`hugo = "` + docsHugoVersion + `"`,
		`"github:sass/dart-sass" = "` + docsDartSassVersion + `"`,
	}
}

// renderMiseToml renders the mise.toml of a repository that has none. On the
// (practically impossible) event of a template error it falls back to the bare
// tool list, which is a complete mise.toml.
func renderMiseToml() string {
	out, err := RenderTemplate(miseTomlFile, miseTomlTmpl, map[string]any{"Tools": miseTools()})
	if err != nil {
		return "[tools]\n" + strings.Join(miseTools(), "\n") + "\n"
	}
	return out
}

// miseNote returns what the owner of a repository with its own mise
// configuration should add to it for the docs site, or "" when it has none.
func miseNote(root string) string {
	config := miseConfig(root)
	if config == "" {
		return ""
	}
	tools := "\n  " + strings.Join(miseTools(), "\n  ")
	if config == toolVersionsFile {
		return "`" + toolVersionsFile + "` already sets this repository's tools; to build the docs site, add a " +
			miseTomlFile + " with:\n  [tools]" + tools
	}
	return config + " already exists, so golem leaves it alone. Add these to its [tools] for the docs site:" + tools
}

// NewDocsSiteMiseNote returns the mise note for a docs site about to be created
// in the repository at root, or "" when there is none to give. It is for callers
// that write the render plan instead of running the generator.
func NewDocsSiteMiseNote(root string) string {
	if docsSiteExists(root) || externalDocsSite(root) != "" {
		return ""
	}
	return miseNote(root)
}
