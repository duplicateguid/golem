package plugin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// explicitSourceRe is the "owner/name:plugin" install source (§1.5 point 2).
// Its repo part admits no ':' or '@', so no URL matches it.
var explicitSourceRe = regexp.MustCompile(`^([A-Za-z0-9](?:-?[A-Za-z0-9]){0,38}/[A-Za-z0-9._-]+):([^:]+)$`)

// hookStdout receives the standard output of lifecycle hooks.
var hookStdout io.Writer = os.Stdout

// SendHookOutput sends what lifecycle hooks print on stdout to w until the
// returned function is called: a command whose stdout is a document keeps it
// clean this way.
func SendHookOutput(w io.Writer) (restore func()) {
	old := hookStdout
	hookStdout = w
	return func() { hookStdout = old }
}

// splitSource returns the plugin name and the explicit repo that an install
// source and the --repo value name. repo is "" when neither names one, and
// name is then the source unchanged.
func splitSource(source, repoFlag string) (name, repo string, err error) {
	name, repo = source, repoFlag
	if m := explicitSourceRe.FindStringSubmatch(source); m != nil {
		if repoFlag != "" && !strings.EqualFold(repoFlag, m[1]) {
			return "", "", fmt.Errorf("%q names the repo %s, but --repo names %s", source, m[1], repoFlag)
		}
		name, repo = m[2], m[1]
		if !pluginNameRe.MatchString(name) {
			return "", "", fmt.Errorf("%q is not a plugin name", name)
		}
	}
	if repo == "" {
		return name, "", nil
	}
	if err := index.ValidateRepoName(repo); err != nil {
		return "", "", err
	}
	if !namedSource(name) {
		return "", "", errors.New("--repo applies to a plugin name, not to " + source)
	}
	return name, repo, nil
}

// resolveSource resolves a name in the repo the user named, or through the
// index when they named none.
func resolveSource(name, repo, pluginDir string) (*indexedPlugin, bool, error) {
	if repo != "" {
		return resolveExplicit(name, repo, pluginDir)
	}
	return resolveIndexed(name, pluginDir)
}

// SourceName is the plugin name an install source asks for: the manifest's for
// a plugin directory, the plugin part of "owner/name:plugin", and otherwise
// the source itself.
func SourceName(source string) string {
	if dir := expandTilde(source); isPluginDir(dir) {
		if m, err := ParseManifest(filepath.Join(dir, ManifestFileName)); err == nil {
			return m.Name
		}
	}
	name, _, err := splitSource(source, "")
	if err != nil {
		return source
	}
	return name
}

// isPluginDir reports whether source is the path of a directory holding a
// plugin; a bare name is not a path.
func isPluginDir(source string) bool {
	if !isLocalPath(source) {
		return false
	}
	_, err := osStat(filepath.Join(source, ManifestFileName))
	return err == nil
}

// SourceRepo is the "owner/name" a release install record names, "" for any
// other record.
func SourceRepo(source *SourceInfo) string {
	if source == nil || source.Type != sourceTypeRelease {
		return ""
	}
	return recordedRepo(source)
}
