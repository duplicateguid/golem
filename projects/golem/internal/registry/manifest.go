// Package registry provides a minimal, native Go client for the Docker
// Registry v2 API as exposed by Artifactory, plus the Artifactory storage
// API used to delete a tag. It is intentionally hand-rolled over net/http
// (no OCI SDK) to match golem's thin-dependency philosophy and to keep full
// control over multi-arch manifest handling (capture and re-PUT by reference).
package registry

import "strings"

// Media types accepted when fetching a manifest. Multi-arch indexes are listed
// first so Artifactory returns the index by reference rather than resolving it
// to a single platform manifest.
const (
	MediaTypeOCIIndex           = "application/vnd.oci.image.index.v1+json"
	MediaTypeDockerManifestList = "application/vnd.docker.distribution.manifest.list.v2+json"
	MediaTypeOCIManifest        = "application/vnd.oci.image.manifest.v1+json"
	MediaTypeDockerManifest     = "application/vnd.docker.distribution.manifest.v2+json"
)

// manifestAcceptTypes is the ordered set of media types sent in the Accept
// header on manifest GETs.
var manifestAcceptTypes = []string{
	MediaTypeOCIIndex,
	MediaTypeDockerManifestList,
	MediaTypeOCIManifest,
	MediaTypeDockerManifest,
}

// manifestAcceptHeader is the pre-joined Accept header value. Computed once at
// package init because AcceptHeader is called on every manifest GET, and the
// media-type set never changes at runtime.
var manifestAcceptHeader = strings.Join(manifestAcceptTypes, ", ")

// AcceptHeader returns the comma-joined Accept header value for manifest GETs.
func AcceptHeader() string {
	return manifestAcceptHeader
}

// Manifest is a registry manifest captured by reference. Body holds the exact
// bytes returned by the registry and MUST be re-PUT verbatim (never
// re-serialized) so that multi-arch indexes and their digests are preserved.
type Manifest struct {
	// MediaType is the exact Content-Type returned by the registry.
	MediaType string
	// Digest is the Docker-Content-Digest header returned by the registry.
	Digest string
	// Body is the raw, unmodified manifest payload.
	Body []byte
}
