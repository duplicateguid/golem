package registry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// failingTransport always fails, deterministically exercising the
// error-wrapping paths in each method without relying on real network state.
type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial refused")
}

// failingClient returns a Client whose HTTP transport always errors.
func failingClient() Client {
	return New(Config{
		BaseURL:  "http://registry.invalid",
		RepoKey:  "r",
		Username: "u",
		Password: "p",
		Client:   &http.Client{Transport: failingTransport{}},
	})
}

func TestClient_NetworkErrors(t *testing.T) {
	t.Parallel()
	c := failingClient()
	ctx := context.Background()

	if _, err := c.Catalog(ctx); err == nil || !strings.Contains(err.Error(), "catalog") {
		t.Errorf("Catalog: expected wrapped error, got %v", err)
	}
	if _, err := c.ListTags(ctx, "alpha"); err == nil || !strings.Contains(err.Error(), "list tags") {
		t.Errorf("ListTags: expected wrapped error, got %v", err)
	}
	if _, err := c.GetManifest(ctx, "alpha", "1.0.0"); err == nil || !strings.Contains(err.Error(), "get manifest") {
		t.Errorf("GetManifest: expected wrapped error, got %v", err)
	}
	if _, err := c.PutManifest(ctx, "alpha", "latest", Manifest{}); err == nil || !strings.Contains(err.Error(), "put manifest") {
		t.Errorf("PutManifest: expected wrapped error, got %v", err)
	}
	if err := c.DeleteTag(ctx, "alpha", "latest"); err == nil || !strings.Contains(err.Error(), "delete tag") {
		t.Errorf("DeleteTag: expected wrapped error, got %v", err)
	}
}

func TestClient_InvalidRequestURL(t *testing.T) {
	t.Parallel()
	// A control character in the base URL makes http.NewRequestWithContext fail
	// before any network call, covering the do() request-build error path.
	c := New(Config{BaseURL: "http://example.com/\x7f", RepoKey: "r"})
	if _, err := c.Catalog(context.Background()); err == nil {
		t.Fatal("expected request-build error for invalid URL")
	}
}

func TestCatalog_InvalidJSON(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{not-json"))
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})
	if _, err := c.Catalog(context.Background()); err == nil || !strings.Contains(err.Error(), "decoding") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestListTags_InvalidJSON(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{not-json"))
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})
	if _, err := c.ListTags(context.Background(), "alpha"); err == nil || !strings.Contains(err.Error(), "decoding") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestListTags_UnexpectedStatus(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})
	_, err := c.ListTags(context.Background(), "alpha")
	var se *StatusError
	if err == nil || !errors.As(err, &se) || se.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 StatusError, got %v", err)
	}
	if !strings.Contains(se.Op, "alpha") {
		t.Fatalf("expected Op to include image, got %q", se.Op)
	}
}

func TestPutManifest_UnexpectedStatus(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("denied"))
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})
	_, err := c.PutManifest(context.Background(), "alpha", "latest", Manifest{MediaType: MediaTypeOCIIndex})
	var se *StatusError
	if err == nil || !errors.As(err, &se) || se.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 StatusError, got %v", err)
	}
	if !strings.Contains(se.Op, "alpha:latest") {
		t.Fatalf("expected Op to include image tag, got %q", se.Op)
	}
}

func TestDeleteTag_UnexpectedStatus(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})
	err := c.DeleteTag(context.Background(), "alpha", "latest")
	var se *StatusError
	if err == nil || !errors.As(err, &se) || se.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 StatusError, got %v", err)
	}
	if !strings.Contains(se.Op, "alpha:latest") {
		t.Fatalf("expected Op to include image tag, got %q", se.Op)
	}
}

func TestDeleteTag_ToleratesNotFound(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, RepoKey: "r"})
	if err := c.DeleteTag(context.Background(), "alpha", "latest"); err != nil {
		t.Fatalf("404 on delete should be tolerated, got %v", err)
	}
}

func TestCredentialHint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		hint string
		want string
	}{
		{name: "default", hint: "", want: "$REGISTRY_USER:$REGISTRY_PASSWORD"},
		{name: "custom", hint: "$CI_USR:$CI_PAT", want: "$CI_USR:$CI_PAT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := (Config{CredentialHint: tt.hint}).credentialHint(); got != tt.want {
				t.Errorf("credentialHint() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPreviewCommands_RenderCurlWithoutRequest(t *testing.T) {
	t.Parallel()
	var printed []string
	c := New(Config{
		BaseURL:      "https://art.example/artifactory",
		RepoKey:      "rel-local",
		Verbose:      true,
		PrintCommand: func(s string) { printed = append(printed, s) },
	}).(CommandPreviewer)

	c.PreviewDeleteTag("alpha", "latest")
	c.PreviewPutManifest("alpha", "latest", Manifest{MediaType: MediaTypeOCIIndex, Body: []byte(`{}`)})

	if len(printed) != 2 {
		t.Fatalf("expected 2 rendered commands, got %d: %v", len(printed), printed)
	}
	if !strings.Contains(printed[0], "DELETE") || !strings.Contains(printed[0], "alpha/latest") {
		t.Errorf("delete preview missing pieces: %q", printed[0])
	}
	if !strings.Contains(printed[1], "PUT") || !strings.Contains(printed[1], "/manifests/latest") {
		t.Errorf("put preview missing pieces: %q", printed[1])
	}
	if !strings.Contains(printed[0], "$REGISTRY_USER:$REGISTRY_PASSWORD") {
		t.Errorf("expected default credential hint in preview, got %q", printed[0])
	}
}

func TestPreviewCommands_SilentWhenNotVerbose(t *testing.T) {
	t.Parallel()
	var printed int
	c := New(Config{
		BaseURL:      "https://art.example/artifactory",
		RepoKey:      "rel-local",
		Verbose:      false,
		PrintCommand: func(string) { printed++ },
	}).(CommandPreviewer)

	c.PreviewDeleteTag("alpha", "latest")
	c.PreviewPutManifest("alpha", "latest", Manifest{})
	if printed != 0 {
		t.Errorf("expected no output when not verbose, got %d", printed)
	}
}
