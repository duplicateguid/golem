package builder

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"udit.ca/golem/internal/layout"
)

// ProjectType represents whether a project builds an executable or a library.
type ProjectType string

const (
	ProjectTypeExecutable ProjectType = "executable"
	ProjectTypeLibrary    ProjectType = "library"
)

// DetectGoProjectType scans *.go files in the project root directory for
// package main. If found the project is an executable; otherwise a library.
func DetectGoProjectType(projectDir string) (ProjectType, string) {
	// Check root directory first.
	if pType, reason := detectGoMainInDir(projectDir, ""); pType == ProjectTypeExecutable {
		return pType, reason
	}

	// Fall back to checking cmd/ subdirectory (kubebuilder/operator-sdk convention).
	if pType, reason := detectGoMainInDir(filepath.Join(projectDir, "cmd"), "cmd/"); pType == ProjectTypeExecutable {
		return pType, reason
	}

	return ProjectTypeLibrary, "no main package found"
}

// DetectGoBuildPackageType classifies a Go project whose binary is built from
// buildPackage (the --build-package value). An empty or root package falls
// back to DetectGoProjectType. A local directory such as "./cmd/app", a local
// .go file, or an import path inside the project's own module is inspected
// directly: package main there means an executable, and anything else is an
// error, because an explicit build package that cannot produce a binary would
// otherwise be treated as a library and silently emit nothing.
//
// Any other value (an import path outside the module or a "..." pattern)
// cannot be inspected and is an error too: "go build -o" on a non-main
// package exits 0 and writes an archive rather than an executable, so
// guessing either type could still succeed silently. Callers must pass an
// explicit --type for such values.
func DetectGoBuildPackageType(projectDir, buildPackage string) (ProjectType, string, error) {
	rel, ok := localBuildPackagePath(projectDir, buildPackage)
	if !ok {
		return "", "", fmt.Errorf("--build-package %s cannot be inspected for package main: pass --type executable or --type library explicitly", buildPackage)
	}
	if rel == "." {
		pType, reason := DetectGoProjectType(projectDir)
		return pType, reason, nil
	}
	pType, reason := detectGoMainAtPath(projectDir, rel)
	if pType == ProjectTypeExecutable {
		return pType, reason, nil
	}
	return "", "", fmt.Errorf("--build-package %s cannot produce a binary (%s): point it at a package main, or pass --type library to run vet and tests only", buildPackage, reason)
}

// localBuildPackagePath maps a --build-package value to a cleaned,
// slash-separated path relative to projectDir. Empty values, local paths and
// import paths inside the module declared by projectDir/go.mod are mappable;
// "..." patterns and foreign import paths are not.
func localBuildPackagePath(projectDir, pkg string) (string, bool) {
	if pkg == "" {
		return ".", true
	}
	if strings.Contains(pkg, "...") {
		return "", false
	}
	if isLocalGoPackagePath(pkg) {
		return filepath.ToSlash(filepath.Clean(pkg)), true
	}
	module := extractModuleName(projectDir, "")
	if module == "" {
		return "", false
	}
	if pkg == module {
		return ".", true
	}
	if rest, found := strings.CutPrefix(pkg, module+"/"); found {
		return path.Clean(rest), true
	}
	return "", false
}

// detectGoMainAtPath checks a cleaned, project-relative build package for
// package main. go build accepts a single .go file as well as a directory.
func detectGoMainAtPath(projectDir, cleaned string) (ProjectType, string) {
	if !strings.HasSuffix(cleaned, ".go") {
		return detectGoMainInDir(filepath.Join(projectDir, cleaned), cleaned+"/")
	}
	if hasPackageMain(filepath.Join(projectDir, cleaned)) {
		return ProjectTypeExecutable, "found package main in " + cleaned
	}
	return ProjectTypeLibrary, "no package main in " + cleaned
}

// isLocalGoPackagePath reports whether pkg is a filesystem-relative package
// path ("./x", "../x" or ".") rather than an import path.
func isLocalGoPackagePath(pkg string) bool {
	p := filepath.ToSlash(pkg)
	return p == "." || p == ".." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../")
}

// detectGoMainInDir checks for package main in *.go files within the given directory.
func detectGoMainInDir(dir, prefix string) (ProjectType, string) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(matches) == 0 {
		if prefix == "" {
			return ProjectTypeLibrary, "no Go files found"
		}
		return ProjectTypeLibrary, "no Go files found in " + prefix
	}
	for _, f := range matches {
		if hasPackageMain(f) {
			return ProjectTypeExecutable, fmt.Sprintf("found package main in %s%s", prefix, filepath.Base(f))
		}
	}
	if prefix == "" {
		return ProjectTypeLibrary, "no main package found"
	}
	return ProjectTypeLibrary, "no main package found in " + prefix
}

// hasPackageMain returns true if the file declares package main.
func hasPackageMain(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "/*") {
			continue
		}
		if strings.HasPrefix(line, "package ") {
			return line == "package main"
		}
	}
	return false
}

// DetectJavaProjectType parses pom.xml for the <packaging> element.
// pom or jar → library; war/ear → executable.
// Defaults to executable when pom.xml is absent or unparseable.
func DetectJavaProjectType(projectDir string) (ProjectType, string) {
	pomPath := filepath.Join(projectDir, "pom.xml")
	data, err := os.ReadFile(pomPath)
	if err != nil {
		return ProjectTypeExecutable, "no pom.xml found, defaulting to executable"
	}

	type pomProject struct {
		Packaging string `xml:"packaging"`
	}

	var pom pomProject
	if err := xml.Unmarshal(data, &pom); err != nil {
		return ProjectTypeExecutable, "failed to parse pom.xml, defaulting to executable"
	}

	packaging := strings.ToLower(strings.TrimSpace(pom.Packaging))
	switch packaging {
	case "", "jar", "pom":
		if packaging == "" {
			return ProjectTypeLibrary, "no packaging specified (defaults to jar)"
		}
		return ProjectTypeLibrary, fmt.Sprintf("packaging is %q", packaging)
	case "war", "ear":
		return ProjectTypeExecutable, fmt.Sprintf("packaging is %q", packaging)
	default:
		return ProjectTypeExecutable, fmt.Sprintf("packaging is %q", packaging)
	}
}

// DetectDotnetProjectType scans *.csproj files for the <OutputType> element.
// Exe/WinExe → executable; Library or absent → library.
func DetectDotnetProjectType(projectDir string) (ProjectType, string) {
	matches, err := filepath.Glob(filepath.Join(projectDir, "*.csproj"))
	if err != nil || len(matches) == 0 {
		return ProjectTypeLibrary, "no .csproj files found, defaulting to library"
	}

	type propertyGroup struct {
		OutputType string `xml:"OutputType"`
	}
	type csprojProject struct {
		PropertyGroups []propertyGroup `xml:"PropertyGroup"`
	}

	for _, f := range matches {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}

		var proj csprojProject
		if err := xml.Unmarshal(data, &proj); err != nil {
			continue
		}

		for _, pg := range proj.PropertyGroups {
			outputType := strings.TrimSpace(pg.OutputType)
			switch strings.ToLower(outputType) {
			case "exe", "winexe":
				return ProjectTypeExecutable, fmt.Sprintf("OutputType is %q in %s", outputType, filepath.Base(f))
			case "library":
				return ProjectTypeLibrary, fmt.Sprintf("OutputType is Library in %s", filepath.Base(f))
			}
		}
	}

	return ProjectTypeLibrary, "no OutputType specified (defaults to Library)"
}

var (
	// bloodStringOrComment matches a string literal or a line comment, the two
	// places of a manifest where "entry:" is not a field. Blood has no block
	// comments.
	bloodStringOrComment = regexp.MustCompile(`"(?:\\.|[^"\\\n])*"|//[^\n]*`)
	bloodEntryField      = regexp.MustCompile(`\bentry\s*:`)
)

// DetectBloodProjectType reports an executable when entry (--entry) is given or
// package.blood has an entry field, else a library.
func DetectBloodProjectType(projectDir, entry string) (ProjectType, string) {
	if entry != "" {
		return ProjectTypeExecutable, "--entry is given"
	}
	manifest := filepath.Join(projectDir, bloodPackageManifest)
	if hasBloodEntryField(manifest) {
		return ProjectTypeExecutable, bloodPackageManifest + " has an entry field"
	}
	if fileExists(filepath.Join(projectDir, bloodWorkspaceManifest)) {
		return ProjectTypeLibrary, "workspace root without an entry; --entry builds one of its programs"
	}
	if fileExists(manifest) {
		return ProjectTypeLibrary, bloodPackageManifest + " has no entry field"
	}
	return ProjectTypeLibrary, "no " + bloodPackageManifest + " found"
}

// hasBloodEntryField reports whether the manifest at path declares an entry
// outside comments and strings. An unreadable file has none.
func hasBloodEntryField(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	code := bloodStringOrComment.ReplaceAllStringFunc(string(data), func(match string) string {
		if strings.HasPrefix(match, `"`) {
			return `""`
		}
		return ""
	})
	return bloodEntryField.MatchString(code)
}

// PythonBuildSystem identifies the Python dependency/build toolchain used by a
// project. golem is the single source of truth: it detects the system and
// passes an explicit value to the build image, falling back to PythonBuildAuto
// when no specific toolchain markers are present (a bare PEP 621 pyproject.toml,
// or a directory with no recognized Python build-system markers).
type PythonBuildSystem string

const (
	// PythonBuildUv is the uv toolchain (pyproject.toml + uv.lock).
	PythonBuildUv PythonBuildSystem = "uv"
	// PythonBuildPoetry is Poetry (pyproject.toml [tool.poetry] or poetry.lock).
	PythonBuildPoetry PythonBuildSystem = "poetry"
	// PythonBuildRequirements is legacy pip + requirements.txt.
	PythonBuildRequirements PythonBuildSystem = "requirements"
	// PythonBuildAuto defers detection to the build image for bare PEP 621
	// projects or directories with no recognized Python build-system markers.
	PythonBuildAuto PythonBuildSystem = "auto"
)

// DetectPythonBuildSystem inspects projectDir for build-system markers and
// returns the detected system plus a human-readable reason. Precedence:
// uv.lock → uv; [tool.poetry] or poetry.lock → poetry; requirements.txt →
// requirements; a bare pyproject.toml → auto. Detection is golem-side only;
// the image enforces the lockfile policy downstream (a lockless pyproject
// resolved to auto fails fast there, and legacy requirements is
// validation-only).
func DetectPythonBuildSystem(projectDir string) (PythonBuildSystem, string) {
	if fileExists(filepath.Join(projectDir, "uv.lock")) {
		return PythonBuildUv, "found uv.lock"
	}

	pyproject := filepath.Join(projectDir, "pyproject.toml")
	hasPyproject := fileExists(pyproject)
	if (hasPyproject && fileContains(pyproject, "[tool.poetry]")) ||
		fileExists(filepath.Join(projectDir, "poetry.lock")) {
		return PythonBuildPoetry, "found Poetry markers ([tool.poetry] or poetry.lock)"
	}

	if fileExists(filepath.Join(projectDir, "requirements.txt")) {
		return PythonBuildRequirements, "found requirements.txt"
	}

	if hasPyproject {
		return PythonBuildAuto, "found PEP 621 pyproject.toml (no uv/poetry markers)"
	}

	return PythonBuildAuto, "no recognized Python build-system markers"
}

// fileExists reports whether path exists and is a regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// fileContains reports whether the file at path contains substr. A read error
// (missing/unreadable file) yields false. An empty substr matches any readable file.
func fileContains(path, substr string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()

	if substr == "" {
		return true
	}
	return streamContains(file, []byte(substr))
}

// streamContains reports whether r contains needle, reading into a fixed
// window buffer and carrying up to len(needle)-1 bytes across chunk boundaries
// without per-chunk allocations. needle must be non-empty (guaranteed by
// fileContains). Non-EOF read errors yield false.
func streamContains(r io.Reader, needle []byte) bool {
	const chunkSize = 32 * 1024

	overlapLen := len(needle) - 1
	window := make([]byte, overlapLen+chunkSize)
	carriedLen := 0

	for {
		n, readErr := r.Read(window[carriedLen : carriedLen+chunkSize])
		if readErr != nil && readErr != io.EOF {
			return false
		}
		if n > 0 {
			validLen := carriedLen + n
			if bytes.Contains(window[:validLen], needle) {
				return true
			}
			carriedLen = overlapLen
			if validLen < overlapLen {
				carriedLen = validLen
			}
			copy(window[:carriedLen], window[validLen-carriedLen:validLen])
		}
		if readErr != nil {
			return false
		}
	}
}

// ResolveProjectDir returns explicitDir if set, otherwise the project of that
// name in the projects directory of the repository in the working directory.
func ResolveProjectDir(projectName, explicitDir string) string {
	if explicitDir != "" {
		return explicitDir
	}
	return filepath.Join(layout.For(".").Projects, projectName)
}

// ResolveGoBinaryName returns explicitName if set, otherwise projectName.
func ResolveGoBinaryName(projectName, explicitName string) string {
	if explicitName != "" {
		return explicitName
	}
	return projectName
}

// ResolveGoArtifactDir returns explicitDir if set, otherwise "artifacts/projects/<projectName>".
func ResolveGoArtifactDir(projectName, explicitDir string) string {
	if explicitDir != "" {
		return explicitDir
	}
	return filepath.Join("artifacts", "projects", projectName)
}
