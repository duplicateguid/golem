package generators

import (
	"strings"

	"udit.ca/golem/internal/version"
)

// originRemoteURLFn resolves the git origin remote URL, from which the default
// image vendor is taken. It is a package-level variable so tests can stub it.
var originRemoteURLFn = func(root string) string {
	url, _ := version.NewGitClient(root).RemoteURL()
	return url
}

// trimRemote strips the whitespace, trailing slashes and ".git" suffix a git
// remote URL may carry.
func trimRemote(remote string) string {
	remote = strings.TrimRight(strings.TrimSpace(remote), "/")
	return strings.TrimRight(strings.TrimSuffix(remote, ".git"), "/")
}

// ownerFromRemote returns the path segment before the repository name of a
// hosted git remote URL, or "" when the remote names no owner (no remote, a
// local path or a repository at the host root).
func ownerFromRemote(remote string) string {
	segments := strings.Split(strings.Trim(hostedRepoPath(trimRemote(remote)), "/"), "/")
	if len(segments) < 2 {
		return ""
	}
	return segments[len(segments)-2]
}

// hostedRepoPath returns the path part of a URL (scheme://host/path) or scp
// (user@host:path) remote. A file URL or local path has no owner, so it
// returns "".
func hostedRepoPath(remote string) string {
	if scheme, rest, ok := strings.Cut(remote, "://"); ok {
		if scheme == "file" {
			return ""
		}
		_, path, _ := strings.Cut(rest, "/")
		return path
	}
	host, path, ok := strings.Cut(remote, ":")
	if !ok || strings.Contains(host, "/") {
		return ""
	}
	return path
}
