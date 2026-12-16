package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCurlCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		method   string
		url      string
		headers  map[string]string
		bodyLen  int
		contains []string
		absent   []string
	}{
		{
			name:     "delete tag",
			method:   http.MethodDelete,
			url:      "https://art.example/artifactory/repo/img/2-latest",
			contains: []string{"curl -sS", `-u '$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT'`, "-X DELETE", "https://art.example/artifactory/repo/img/2-latest"},
			absent:   []string{"--data-binary", "secretpass"},
		},
		{
			name:     "put manifest with body",
			method:   http.MethodPut,
			url:      "https://art.example/artifactory/api/docker/repo/v2/img/manifests/2-latest",
			headers:  map[string]string{"Content-Type": "application/vnd.oci.image.index.v1+json"},
			bodyLen:  512,
			contains: []string{"-X PUT", `-H 'Content-Type: application/vnd.oci.image.index.v1+json'`, "--data-binary @manifest.json", "# manifest.json = 512 bytes"},
		},
		{
			name:     "get omits -X GET",
			method:   http.MethodGet,
			url:      "https://art.example/artifactory/api/docker/repo/v2/img/tags/list",
			contains: []string{"curl -sS", "tags/list"},
			absent:   []string{"-X GET", "--data-binary"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := curlCommand(tt.method, tt.url, "$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT", tt.headers, tt.bodyLen)
			for _, want := range tt.contains {
				if !strings.Contains(got, want) {
					t.Errorf("curlCommand() = %q, want substring %q", got, want)
				}
			}
			for _, no := range tt.absent {
				if strings.Contains(got, no) {
					t.Errorf("curlCommand() = %q, must not contain %q", got, no)
				}
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
	}{
		{in: "simple", want: "simple"},
		{in: "", want: "''"},
		{in: "has space", want: "'has space'"},
		{in: "$VAR:$TOK", want: "'$VAR:$TOK'"},
		{in: "a'b", want: `'a'\''b'`},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			if got := shellQuote(tt.in); got != tt.want {
				t.Errorf("shellQuote(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestClient_VerbosePrintsCurl verifies the client emits a curl command per
// request through the injected PrintCommand only when Verbose is set, and never
// leaks the real password.
func TestClient_VerbosePrintsCurl(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(digestHeader, "sha256:abc")
		w.Header().Set("Content-Type", MediaTypeOCIIndex)
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)

	var printed []string
	cfg := Config{
		BaseURL:        srv.URL,
		RepoKey:        "repo",
		Username:       "ci-user",
		Password:       "super-secret-pat",
		Verbose:        true,
		CredentialHint: "$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT",
		PrintCommand:   func(s string) { printed = append(printed, s) },
	}
	c := New(cfg)

	_, err := c.PutManifest(context.Background(), "img", "2-latest", Manifest{
		MediaType: MediaTypeOCIIndex,
		Digest:    "sha256:abc",
		Body:      []byte(`{"manifests":[]}`),
	})
	if err != nil {
		t.Fatalf("PutManifest: %v", err)
	}

	if len(printed) != 1 {
		t.Fatalf("expected 1 printed command, got %d: %v", len(printed), printed)
	}
	cmd := printed[0]
	for _, want := range []string{"curl -sS", "-X PUT", "--data-binary @manifest.json", "$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("printed command %q missing %q", cmd, want)
		}
	}
	if strings.Contains(cmd, "super-secret-pat") || strings.Contains(cmd, "ci-user") {
		t.Errorf("printed command leaked credentials: %q", cmd)
	}
}

func TestClient_NotVerbose_NoPrint(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tags":[]}`))
	}))
	t.Cleanup(srv.Close)

	var printed int
	cfg := Config{
		BaseURL:      srv.URL,
		RepoKey:      "repo",
		Verbose:      false,
		PrintCommand: func(string) { printed++ },
	}
	c := New(cfg)
	if _, err := c.ListTags(context.Background(), "img"); err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if printed != 0 {
		t.Errorf("expected no printed commands when not verbose, got %d", printed)
	}
}
