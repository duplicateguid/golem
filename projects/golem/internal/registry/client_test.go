package registry

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeArtifactory is a minimal in-memory Docker-registry-over-Artifactory
// test double. It records the last request seen for assertions.
type fakeArtifactory struct {
	t          *testing.T
	repoKey    string
	tags       map[string][]string // image -> tags
	manifests  map[string]Manifest // image/ref -> manifest
	lastAuth   string
	lastAccept string
	lastCT     string
	deleted    []string // "image/tag"
	putDigest  string
}

func newFake(t *testing.T) *fakeArtifactory {
	return &fakeArtifactory{
		t:         t,
		repoKey:   "docker-test-local",
		tags:      map[string][]string{},
		manifests: map[string]Manifest{},
		putDigest: "sha256:put",
	}
}

func (f *fakeArtifactory) handler() http.Handler {
	return http.HandlerFunc(f.serve)
}

func (f *fakeArtifactory) serve(w http.ResponseWriter, r *http.Request) {
	f.lastAuth = r.Header.Get("Authorization")
	f.lastAccept = r.Header.Get("Accept")
	f.lastCT = r.Header.Get("Content-Type")

	switch {
	case strings.HasSuffix(r.URL.Path, "/v2/_catalog"):
		_ = json.NewEncoder(w).Encode(map[string]any{"repositories": keys(f.tags)})
	case strings.HasSuffix(r.URL.Path, "/tags/list"):
		f.serveTags(w, r)
	case strings.Contains(r.URL.Path, "/manifests/"):
		f.serveManifest(w, r)
	default:
		f.serveDelete(w, r)
	}
}

func (f *fakeArtifactory) serveTags(w http.ResponseWriter, r *http.Request) {
	image := between(r.URL.Path, "/v2/", "/tags/list")
	_ = json.NewEncoder(w).Encode(map[string]any{"name": image, "tags": f.tags[image]})
}

func (f *fakeArtifactory) serveManifest(w http.ResponseWriter, r *http.Request) {
	image := between(r.URL.Path, "/v2/", "/manifests/")
	ref := after(r.URL.Path, "/manifests/")
	key := image + "/" + ref
	switch r.Method {
	case http.MethodGet:
		m, ok := f.manifests[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", m.MediaType)
		w.Header().Set(digestHeader, m.Digest)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(m.Body)
	case http.MethodPut:
		w.Header().Set(digestHeader, f.putDigest)
		w.WriteHeader(http.StatusCreated)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeArtifactory) serveDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	// Path: /{repoKey}/{image}/{tag}
	trimmed := strings.TrimPrefix(r.URL.Path, "/"+f.repoKey+"/")
	f.deleted = append(f.deleted, trimmed)
	w.WriteHeader(http.StatusNoContent)
}

func newTestClient(t *testing.T, f *fakeArtifactory) (Client, *httptest.Server) {
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	c := New(Config{
		BaseURL:  srv.URL,
		RepoKey:  f.repoKey,
		Username: "user",
		Password: "pat",
	})
	return c, srv
}

func TestAcceptHeader_MultiArchFirst(t *testing.T) {
	t.Parallel()
	got := AcceptHeader()
	if !strings.HasPrefix(got, MediaTypeOCIIndex) {
		t.Errorf("expected OCI index first, got %q", got)
	}
	for _, mt := range []string{MediaTypeDockerManifestList, MediaTypeOCIManifest, MediaTypeDockerManifest} {
		if !strings.Contains(got, mt) {
			t.Errorf("Accept header missing %q: %q", mt, got)
		}
	}
}

func TestCatalog(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.tags = map[string][]string{"alpha": {"1.0.0"}, "beta": {"2.0.0"}}
	c, _ := newTestClient(t, f)

	got, err := c.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 repos, got %v", got)
	}
	if !strings.HasPrefix(f.lastAuth, "Basic ") {
		t.Errorf("expected Basic auth header, got %q", f.lastAuth)
	}
}

func TestListTags(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.tags = map[string][]string{"alpha": {"1.0.0", "1-latest", "latest"}}
	c, _ := newTestClient(t, f)

	got, err := c.ListTags(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 tags, got %v", got)
	}
}

func TestGetManifest_CapturesByReference(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		mediaType string
		digest    string
		body      string
	}{
		{"oci-index", MediaTypeOCIIndex, "sha256:idx", `{"manifests":[]}`},
		{"docker-list", MediaTypeDockerManifestList, "sha256:list", `{"manifests":[]}`},
		{"single", MediaTypeDockerManifest, "sha256:single", `{"config":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			f.manifests["alpha/2.0.0"] = Manifest{MediaType: tt.mediaType, Digest: tt.digest, Body: []byte(tt.body)}
			c, _ := newTestClient(t, f)

			m, err := c.GetManifest(context.Background(), "alpha", "2.0.0")
			if err != nil {
				t.Fatalf("GetManifest: %v", err)
			}
			if m.MediaType != tt.mediaType || m.Digest != tt.digest || string(m.Body) != tt.body {
				t.Errorf("manifest not captured verbatim: %+v", m)
			}
			if f.lastAccept != AcceptHeader() {
				t.Errorf("expected broad Accept header, got %q", f.lastAccept)
			}
		})
	}
}

func TestGetManifest_NotFound(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	c, _ := newTestClient(t, f)
	_, err := c.GetManifest(context.Background(), "alpha", "9.9.9")
	if err == nil {
		t.Fatal("expected error for missing manifest")
	}
	var se *StatusError
	if !errors.As(err, &se) {
		t.Fatalf("expected StatusError, got %T: %v", err, err)
	}
	if se.StatusCode != http.StatusNotFound || se.Op != "get manifest alpha:9.9.9" {
		t.Fatalf("unexpected status error: %+v", se)
	}
	if !IsNotFound(err) {
		t.Fatal("expected IsNotFound to report true")
	}
}

func TestIsNotFound(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "plain", err: errors.New("not found"), want: false},
		{name: "status 404", err: &StatusError{Op: "get manifest alpha:tag", StatusCode: http.StatusNotFound}, want: true},
		{name: "status 403", err: &StatusError{Op: "get manifest alpha:tag", StatusCode: http.StatusForbidden}, want: false},
		{name: "wrapped 404", err: errors.Join(errors.New("outer"), &StatusError{Op: "get manifest alpha:tag", StatusCode: http.StatusNotFound}), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := IsNotFound(tt.err); got != tt.want {
				t.Fatalf("IsNotFound() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPutManifest_EchoesContentTypeAndReturnsDigest(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.putDigest = "sha256:abc"
	c, _ := newTestClient(t, f)

	m := Manifest{MediaType: MediaTypeOCIIndex, Digest: "sha256:abc", Body: []byte(`{"manifests":[]}`)}
	digest, err := c.PutManifest(context.Background(), "alpha", "1-latest", m)
	if err != nil {
		t.Fatalf("PutManifest: %v", err)
	}
	if digest != "sha256:abc" {
		t.Errorf("expected returned digest sha256:abc, got %q", digest)
	}
	if f.lastCT != MediaTypeOCIIndex {
		t.Errorf("expected Content-Type to echo manifest media type, got %q", f.lastCT)
	}
}

func TestDeleteTag(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	c, _ := newTestClient(t, f)
	if err := c.DeleteTag(context.Background(), "alpha", "1-latest"); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if len(f.deleted) != 1 || f.deleted[0] != "alpha/1-latest" {
		t.Errorf("expected delete of alpha/1-latest, got %v", f.deleted)
	}
}

func TestExpectStatus_Error(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("denied"))
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})

	_, err := c.Catalog(context.Background())
	if err == nil {
		t.Fatal("expected error on 403")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Errorf("expected status in error, got %v", err)
	}
}

// --- helpers ---

func keys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	rest := s[i+len(start):]
	j := strings.Index(rest, end)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func after(s, sep string) string {
	i := strings.Index(s, sep)
	if i < 0 {
		return ""
	}
	return s[i+len(sep):]
}
