package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// digestHeader is the registry response header carrying a manifest's digest.
const digestHeader = "Docker-Content-Digest"

const contentTypeHeader = "Content-Type"

const manifestPathSegment = "/manifests/"

// defaultTimeout is applied when Config.Client is nil.
const defaultTimeout = 2 * time.Minute

// Client talks to an Artifactory-backed Docker registry. All methods are
// safe to call concurrently as they hold no mutable state.
type Client interface {
	// Catalog lists repository (image) names in the configured repo.
	Catalog(ctx context.Context) ([]string, error)
	// ListTags lists the tags for an image.
	ListTags(ctx context.Context, image string) ([]string, error)
	// GetManifest fetches a manifest by tag or digest, capturing its exact
	// Content-Type, Docker-Content-Digest and raw body.
	GetManifest(ctx context.Context, image, ref string) (Manifest, error)
	// PutManifest uploads a manifest under the given tag and returns the
	// registry-reported digest.
	PutManifest(ctx context.Context, image, tag string, m Manifest) (string, error)
	// DeleteTag removes a tag via the Artifactory storage API.
	DeleteTag(ctx context.Context, image, tag string) error
}

// CommandPreviewer renders the equivalent shell command for a mutating
// operation without executing it. Dry-run verbose mode uses this so the
// planned delete + re-PUT are shown exactly as they would run.
type CommandPreviewer interface {
	// PreviewDeleteTag prints the curl equivalent of DeleteTag (no request).
	PreviewDeleteTag(image, tag string)
	// PreviewPutManifest prints the curl equivalent of PutManifest (no request).
	PreviewPutManifest(image, tag string, m Manifest)
}

// httpClient is the default Client implementation.
type httpClient struct {
	cfg  Config
	http *http.Client
}

// New returns a Client for the given configuration.
func New(cfg Config) Client {
	hc := cfg.Client
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	return &httpClient{cfg: cfg, http: hc}
}

// do builds, authenticates and executes a request.
func (c *httpClient) do(ctx context.Context, method, url string, body []byte, headers map[string]string) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rdr)
	if err != nil {
		return nil, err
	}
	c.cfg.addAuth(req)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c.logRequest(method, url, body, headers)
	return c.http.Do(req)
}

// logRequest renders the request as an equivalent curl command and prints it
// when verbose rendering is configured. This keeps golem's "always show the
// final command" contract even though the request is performed natively in Go.
func (c *httpClient) logRequest(method, url string, body []byte, headers map[string]string) {
	if !c.cfg.Verbose || c.cfg.PrintCommand == nil {
		return
	}
	c.cfg.PrintCommand(curlCommand(method, url, c.cfg.credentialHint(), headers, len(body)))
}

// drain reads and closes a response body, returning its bytes.
func drain(resp *http.Response) []byte {
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return b
}

// StatusError is returned when a registry request completes with an
// unexpected HTTP status. It carries the status code so callers can branch
// (for example, skip on 404 but fail on 401/403).
type StatusError struct {
	Op         string // contextual label, e.g. "get manifest alpha:2.0.13"
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s: unexpected status %d: %s", e.Op, e.StatusCode, e.Body)
}

// IsNotFound reports whether err is (or wraps) a registry StatusError with a
// 404 status.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusNotFound
}

// expectStatus closes the body with an error when status is not one of want.
func expectStatus(resp *http.Response, what string, want ...int) error {
	for _, w := range want {
		if resp.StatusCode == w {
			return nil
		}
	}
	body := drain(resp)
	return &StatusError{Op: what, StatusCode: resp.StatusCode, Body: string(body)}
}

func (c *httpClient) Catalog(ctx context.Context) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, c.cfg.v2URL("_catalog"), nil, nil)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if err := expectStatus(resp, "catalog", http.StatusOK); err != nil {
		return nil, err
	}
	var out struct {
		Repositories []string `json:"repositories"`
	}
	if err := json.Unmarshal(drain(resp), &out); err != nil {
		return nil, fmt.Errorf("catalog: decoding response: %w", err)
	}
	return out.Repositories, nil
}

func (c *httpClient) ListTags(ctx context.Context, image string) ([]string, error) {
	url := c.cfg.v2URL(image + "/tags/list")
	resp, err := c.do(ctx, http.MethodGet, url, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list tags for %q: %w", image, err)
	}
	if err := expectStatus(resp, fmt.Sprintf("list tags %s", image), http.StatusOK); err != nil {
		return nil, err
	}
	var out struct {
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(drain(resp), &out); err != nil {
		return nil, fmt.Errorf("list tags for %q: decoding response: %w", image, err)
	}
	return out.Tags, nil
}

func (c *httpClient) GetManifest(ctx context.Context, image, ref string) (Manifest, error) {
	url := c.cfg.v2URL(image + manifestPathSegment + ref)
	resp, err := c.do(ctx, http.MethodGet, url, nil, map[string]string{"Accept": AcceptHeader()})
	if err != nil {
		return Manifest{}, fmt.Errorf("get manifest %s:%s: %w", image, ref, err)
	}
	if err := expectStatus(resp, fmt.Sprintf("get manifest %s:%s", image, ref), http.StatusOK); err != nil {
		return Manifest{}, err
	}
	return Manifest{
		MediaType: resp.Header.Get(contentTypeHeader),
		Digest:    resp.Header.Get(digestHeader),
		Body:      drain(resp),
	}, nil
}

func (c *httpClient) PutManifest(ctx context.Context, image, tag string, m Manifest) (string, error) {
	url := c.cfg.v2URL(image + manifestPathSegment + tag)
	resp, err := c.do(ctx, http.MethodPut, url, m.Body, map[string]string{contentTypeHeader: m.MediaType})
	if err != nil {
		return "", fmt.Errorf("put manifest %s:%s: %w", image, tag, err)
	}
	if err := expectStatus(resp, fmt.Sprintf("put manifest %s:%s", image, tag), http.StatusCreated, http.StatusOK); err != nil {
		return "", err
	}
	digest := resp.Header.Get(digestHeader)
	_ = drain(resp)
	return digest, nil
}

func (c *httpClient) DeleteTag(ctx context.Context, image, tag string) error {
	url := c.cfg.storageTagURL(image, tag)
	resp, err := c.do(ctx, http.MethodDelete, url, nil, nil)
	if err != nil {
		return fmt.Errorf("delete tag %s:%s: %w", image, tag, err)
	}
	// Artifactory returns 204 on delete; tolerate 200 and 404 (already gone).
	if err := expectStatus(resp, fmt.Sprintf("delete tag %s:%s", image, tag), http.StatusNoContent, http.StatusOK, http.StatusNotFound); err != nil {
		return err
	}
	_ = drain(resp)
	return nil
}

// PreviewDeleteTag prints the curl equivalent of DeleteTag without issuing it.
func (c *httpClient) PreviewDeleteTag(image, tag string) {
	c.logRequest(http.MethodDelete, c.cfg.storageTagURL(image, tag), nil, nil)
}

// PreviewPutManifest prints the curl equivalent of PutManifest without issuing it.
func (c *httpClient) PreviewPutManifest(image, tag string, m Manifest) {
	c.logRequest(http.MethodPut, c.cfg.v2URL(image+manifestPathSegment+tag), m.Body,
		map[string]string{contentTypeHeader: m.MediaType})
}
