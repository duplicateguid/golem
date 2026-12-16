package hauler

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// ParseHaulerManifest
// ---------------------------------------------------------------------------

func TestParseHaulerManifest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		data       string
		wantErr    string
		wantCharts int
		wantImages int
	}{
		{
			name: "multi-doc with charts and images",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Charts
metadata:
  name: my-charts
spec:
  charts:
    - name: nginx
      repoURL: https://charts.bitnami.com/bitnami
      version: "15.0.0"
---
apiVersion: content.hauler.cattle.io/v1
kind: Images
metadata:
  name: my-images
spec:
  images:
    - name: docker.io/library/nginx:1.25
    - name: docker.io/library/redis:7
`,
			wantCharts: 1,
			wantImages: 2,
		},
		{
			name: "charts only",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Charts
metadata:
  name: c
spec:
  charts:
    - name: grafana
      repoURL: https://grafana.github.io/helm-charts
      version: "7.0.0"
`,
			wantCharts: 1,
			wantImages: 0,
		},
		{
			name: "images only",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Images
metadata:
  name: i
spec:
  images:
    - name: docker.io/library/alpine:3.18
`,
			wantCharts: 0,
			wantImages: 1,
		},
		{
			name: "files document is skipped",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Files
metadata:
  name: f
spec:
  files:
    - path: https://example.com/a.tar.gz
`,
			wantCharts: 0,
			wantImages: 0,
		},
		{
			name:       "empty document",
			data:       ``,
			wantCharts: 0,
			wantImages: 0,
		},
		{
			name: "unknown kind is silently skipped",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Secrets
metadata:
  name: s
spec: {}
`,
		},
		{
			name:    "invalid YAML",
			data:    `apiVersion: [broken`,
			wantErr: "did not find expected",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParseHaulerManifest([]byte(tc.data))

			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got.Charts) != tc.wantCharts {
				t.Errorf("charts = %d, want %d", len(got.Charts), tc.wantCharts)
			}
			if len(got.Images) != tc.wantImages {
				t.Errorf("images = %d, want %d", len(got.Images), tc.wantImages)
			}
		})
	}
}

// TestParseHaulerManifest_MalformedDocs exercises the decode-error branches in
// decodeNextHaulerDoc and unmarshalHaulerKind: a document whose shape does not
// match the concrete hauler type must surface a descriptive error.
func TestParseHaulerManifest_MalformedDocs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{
			name:    "top-level sequence cannot be inspected for kind",
			data:    "- one\n- two\n",
			wantErr: "inspecting hauler document kind",
		},
		{
			name: "charts spec is not a list",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Charts
spec:
  charts: "not a list"
`,
			wantErr: "parsing hauler Charts document",
		},
		{
			name: "images spec is not a list",
			data: `apiVersion: content.hauler.cattle.io/v1
kind: Images
spec:
  images: "not a list"
`,
			wantErr: "parsing hauler Images document",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParseHaulerManifest([]byte(tc.data))
			if err == nil {
				t.Fatalf("ParseHaulerManifest() expected error containing %q, got %+v", tc.wantErr, got)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ParseHaulerManifest() error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}
