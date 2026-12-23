package harness

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A workspace fixture is a whole repository in one archive: comment lines, then
// each file as a `-- path --` line followed by its content. A single archive,
// rather than a tree of files, keeps the files out of reach of tools that act on
// the paths it contains: a nested .gitignore, .github/workflows or docs/go.mod
// would otherwise be read by git, GitHub or Renovate as the repository's own.

// PreviousNameFixture is the archive of a repository generated under the tool's
// previous name, relative to the golem module root.
const PreviousNameFixture = "internal/generators/testdata/previous_name_workspace.txtar"

// FixtureRepoName is the directory name of a fixture repository.
// sonar.projectKey is derived from it, so two trees that are compared must use
// the same one.
const FixtureRepoName = "repo"

// FixtureRepoInputs is a repository with nothing generated: one project per
// build language plus an unrecognised one, two charts and a container, so that
// generating from it renders every kind of managed task. Keys are
// slash-separated paths.
var FixtureRepoInputs = map[string]string{
	"version.yaml":                  "major: 1\nminor: 0\npatch: 0\n",
	"projects/api/go.mod":           "module example.com/api\n\ngo 1.23\n",
	"projects/web/package.json":     "{\n  \"name\": \"web\",\n  \"version\": \"1.0.0\"\n}\n",
	"projects/tool/pyproject.toml":  "[project]\nname = \"tool\"\nversion = \"1.0.0\"\n",
	"projects/svc/svc.csproj":       "<Project Sdk=\"Microsoft.NET.Sdk\"></Project>\n",
	"projects/lib/pom.xml":          "<project></project>\n",
	"projects/misc/README.md":       "# misc\n",
	"helm-charts/my-app/Chart.yaml": "apiVersion: v2\nname: my-app\nversion: 0.1.0\n",
	"helm-charts/my-db/Chart.yaml":  "apiVersion: v2\nname: my-db\nversion: 0.1.0\n",
	"images/api/Dockerfile":         "FROM scratch\n",
}

// archiveFileRe matches the line that opens a file in a workspace archive.
var archiveFileRe = regexp.MustCompile(`^-- (\S+) --$`)

// DecodeWorkspaceArchive returns the files of a workspace archive keyed by
// slash-separated path.
func DecodeWorkspaceArchive(archive string) (map[string]string, error) {
	files := make(map[string]string)
	current := ""
	for _, line := range strings.SplitAfter(archive, "\n") {
		if m := archiveFileRe.FindStringSubmatch(strings.TrimSuffix(line, "\n")); m != nil {
			current = m[1]
			files[current] = ""
			continue
		}
		if current != "" {
			files[current] += line
		}
	}
	if len(files) == 0 {
		return nil, errors.New("the workspace archive holds no files")
	}
	return files, nil
}

// ReadWorkspaceArchive returns the files of the workspace archive at path.
func ReadWorkspaceArchive(path string) (map[string]string, error) {
	archive, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecodeWorkspaceArchive(string(archive))
}

// WriteRepoFiles writes files, keyed by slash-separated path, under root.
func WriteRepoFiles(root string, files map[string]string) error {
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
