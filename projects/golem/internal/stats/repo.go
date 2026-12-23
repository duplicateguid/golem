package stats

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// maxFileName keeps the file name of a repo with a very long path valid.
const maxFileName = 150

// RepoID names the repository dir is in, the same for every clone of it: the
// host and path of its origin remote, such as "github.com/acme/shop". A
// repository without a remote is named by its directory.
func RepoID(dir string) string {
	if remote, err := version.NewGitClient(dir).RemoteURL(); err == nil {
		if id := remoteID(remote); id != "" {
			return id
		}
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = dir
	if out, err := cmd.Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// scpRemote matches the short SSH form, git@github.com:acme/shop.git.
var scpRemote = regexp.MustCompile(`^(?:[^@/]+@)?([^/:]{2,}):([^/].*|/.*)$`)

// remoteID reduces the URL of a remote to host and path. Credentials in the URL
// are dropped. It returns "" for a remote that is a local directory.
func remoteID(remote string) string {
	host, path := "", ""
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else if m := scpRemote.FindStringSubmatch(remote); m != nil {
		host, path = m[1], m[2]
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return strings.ToLower(host + "/" + path)
}

// fileName is the file that holds the runs of a repository.
func fileName(repo string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case r == '/':
			return '_'
		case r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			return r
		default:
			return '-'
		}
	}, strings.ReplaceAll(repo, "_", "//"))
	if len(name) > maxFileName {
		sum := sha256.Sum256([]byte(repo))
		name = name[:maxFileName] + "-" + hex.EncodeToString(sum[:4])
	}
	return name + fileExt
}
