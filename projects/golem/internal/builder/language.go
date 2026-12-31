package builder

import (
	"io/fs"
	"path/filepath"
)

// BuildLanguage identifies the toolchain used to build a project. It maps
// directly onto a `gol build <lang>` subcommand. An empty value means the
// language could not be determined from the project directory.
type BuildLanguage string

const (
	// LanguageUnknown means no recognized language markers were found.
	LanguageUnknown BuildLanguage = ""
	// LanguageGo is a Go project (go.mod).
	LanguageGo BuildLanguage = "go"
	// LanguageJava is a Java/Maven project (pom.xml).
	LanguageJava BuildLanguage = "java"
	// LanguageDotnet is a .NET project (*.sln or *.csproj).
	LanguageDotnet BuildLanguage = "dotnet"
	// LanguageBlood is a Blood project (package.blood or workspace.blood).
	LanguageBlood BuildLanguage = "blood"
	// LanguagePython is a Python project (pyproject.toml or requirements.txt).
	LanguagePython BuildLanguage = "python"
	// LanguagePnpm is a pnpm/Node project detected via pnpm-lock.yaml or package.json.
	// It is intentionally checked LAST: compiled-language projects that embed a
	// built frontend (e.g. a Go service that bundles Vite output) must still
	// detect as Go/Java/etc. and drive pnpm from their Taskfile rather than
	// switching the build to the Node path.
	LanguagePnpm BuildLanguage = "pnpm"
)

// dotnetWalkSkipDirs are directory names skipped when searching for a nested
// .csproj, to avoid descending into build output / dependency trees.
var dotnetWalkSkipDirs = map[string]bool{
	"artifacts": true,
	"bin":       true,
	"obj":       true,
}

// DetectProjectLanguage inspects projectDir for well-known build markers and
// returns the detected BuildLanguage together with a short human-readable
// reason. Detection order is go → java → dotnet → blood → python → pnpm; when
// nothing matches it returns LanguageUnknown.
//
// Blood comes before Python because its file names are unambiguous and a Blood
// project may hold a requirements.txt for scripts.
//
// pnpm is checked last because compiled-language projects that embed a built
// frontend (e.g. a Go service that bundles Vite output) must still detect as
// Go/Java/etc. and drive pnpm from their Taskfile rather than switching the
// build to the Node path.
func DetectProjectLanguage(projectDir string) (BuildLanguage, string) {
	if fileExists(filepath.Join(projectDir, "go.mod")) {
		return LanguageGo, "found go.mod"
	}

	if fileExists(filepath.Join(projectDir, "pom.xml")) {
		return LanguageJava, "found pom.xml"
	}

	if lang, reason, ok := detectDotnet(projectDir); ok {
		return lang, reason
	}

	if manifest, found := findBloodManifest(projectDir); found {
		return LanguageBlood, "found " + manifest
	}

	if fileExists(filepath.Join(projectDir, "pyproject.toml")) {
		return LanguagePython, "found pyproject.toml"
	}
	if fileExists(filepath.Join(projectDir, "requirements.txt")) {
		return LanguagePython, "found requirements.txt"
	}

	if fileExists(filepath.Join(projectDir, "pnpm-lock.yaml")) {
		return LanguagePnpm, "found pnpm-lock.yaml"
	}
	if fileExists(filepath.Join(projectDir, "package.json")) {
		return LanguagePnpm, "found package.json"
	}

	return LanguageUnknown, "no recognized project language markers"
}

// detectDotnet reports a .NET project when a *.sln or *.csproj exists at the
// project root, or when a *.csproj exists in a subdirectory (a common layout
// where the solution sits at the root and projects live in sub-folders).
func detectDotnet(projectDir string) (BuildLanguage, string, bool) {
	if hasGlobMatch(projectDir, "*.sln") {
		return LanguageDotnet, "found .sln file", true
	}
	if hasGlobMatch(projectDir, "*.csproj") {
		return LanguageDotnet, "found .csproj file", true
	}
	if hasNestedCsproj(projectDir) {
		return LanguageDotnet, "found .csproj in a subdirectory", true
	}
	return LanguageUnknown, "", false
}

// hasGlobMatch reports whether at least one file in dir matches pattern.
func hasGlobMatch(dir, pattern string) bool {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	return err == nil && len(matches) > 0
}

// hasNestedCsproj walks projectDir looking for a *.csproj in any subdirectory,
// skipping build-output and dependency directories as well as dot-directories.
func hasNestedCsproj(projectDir string) bool {
	found := false
	_ = filepath.WalkDir(projectDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if d.IsDir() {
			if path == projectDir {
				return nil
			}
			name := d.Name()
			if dotnetWalkSkipDirs[name] || (len(name) > 0 && name[0] == '.') {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(d.Name()) == ".csproj" {
			found = true
		}
		return nil
	})
	return found
}
