package registry

import (
	"fmt"
	"net/http"
)

// Config configures a registry Client.
type Config struct {
	// BaseURL is the Artifactory base, e.g.
	// "https://artifactory.example.com/artifactory" (no trailing slash).
	BaseURL string
	// RepoKey is the Artifactory Docker repository key, e.g.
	// "docker-hardened-release-local".
	RepoKey string
	// Username and Password are used for HTTP Basic auth. Both the Docker
	// registry v2 API and the Artifactory storage DELETE accept Basic auth.
	Username string
	Password string
	// Client is an optional HTTP client. When nil a default client with a
	// sane timeout is used.
	Client *http.Client
	// Verbose, when true, renders each HTTP request as an equivalent curl
	// command (via PrintCommand) before executing it, so the orchestrator can
	// show the exact "final" command a user could run by hand.
	Verbose bool
	// CredentialHint is the display-only value placed after `curl -u` in
	// verbose output, e.g. "$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT". It is
	// NEVER the real secret. Defaults to "$REGISTRY_USER:$REGISTRY_PASSWORD".
	CredentialHint string
	// PrintCommand prints a rendered curl command line. Nil disables printing.
	PrintCommand func(string)
}

// credentialHint returns the display-only credential placeholder for verbose
// curl rendering, falling back to a generic default.
func (c Config) credentialHint() string {
	if c.CredentialHint != "" {
		return c.CredentialHint
	}
	return "$REGISTRY_USER:$REGISTRY_PASSWORD"
}

// addAuth sets HTTP Basic auth on the request when credentials are configured.
func (c Config) addAuth(req *http.Request) {
	if c.Username != "" || c.Password != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
}

// v2URL builds a Docker registry v2 API URL under the Artifactory docker API
// endpoint: {BaseURL}/api/docker/{RepoKey}/v2/{suffix}.
func (c Config) v2URL(suffix string) string {
	return fmt.Sprintf("%s/api/docker/%s/v2/%s", c.BaseURL, c.RepoKey, suffix)
}

// storageTagURL builds the Artifactory storage URL for a tag folder:
// {BaseURL}/{RepoKey}/{image}/{tag}. Deleting this folder removes the tag's
// mapping so a subsequent re-PUT cannot be served from a stale cache.
func (c Config) storageTagURL(image, tag string) string {
	return fmt.Sprintf("%s/%s/%s/%s", c.BaseURL, c.RepoKey, image, tag)
}
