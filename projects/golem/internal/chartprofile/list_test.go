package chartprofile

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeTree creates each repo-relative path beneath root: a trailing slash
// makes a directory, anything else an empty file.
func writeTree(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		if p[len(p)-1] == '/' {
			if err := os.MkdirAll(full, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("a: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestList(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root,
		"chart-overrides/dev/default/api-overrides.yaml",
		"chart-overrides/dev/default/web-overrides.yaml",
		"chart-overrides/dev/weekly/web-overrides.yaml",
		"chart-overrides/dev/weekly/README.md",
		"chart-overrides/dev/weekly/nested-overrides.yaml/",
		"chart-overrides/dev/adcs/api-overrides.yaml",
		"chart-overrides/dev/empty/",
		"chart-overrides/dev/stray-file.yaml",
		"chart-overrides/hub/default/api-overrides.yaml",
		"chart-overrides/nodefault/qa/web-overrides.yaml",
	)

	tests := []struct {
		name    string
		cluster string
		want    []Profile
		wantErr bool
	}{
		{
			name:    "default first then sorted, non-override entries ignored",
			cluster: "dev",
			want: []Profile{
				{Name: "default", Charts: []string{"api", "web"}},
				{Name: "adcs", Charts: []string{"api"}},
				{Name: "empty"},
				{Name: "weekly", Charts: []string{"web"}},
			},
		},
		{
			name:    "other cluster is independent",
			cluster: "hub",
			want:    []Profile{{Name: "default", Charts: []string{"api"}}},
		},
		{
			name:    "cluster without a default layer",
			cluster: "nodefault",
			want:    []Profile{{Name: "qa", Charts: []string{"web"}}},
		},
		{name: "cluster with no tree", cluster: "staging", want: []Profile{}},
		{name: "invalid cluster name", cluster: "../dev", wantErr: true},
		{name: "empty cluster name", cluster: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := List(root, tt.cluster)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("List() error = nil, want an error (got %v)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("List() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestProfileIsDefault(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: DefaultProfile, want: true},
		{name: "weekly", want: false},
		{name: "", want: false},
	}
	for _, tt := range tests {
		if got := (Profile{Name: tt.name}).IsDefault(); got != tt.want {
			t.Errorf("Profile{%q}.IsDefault() = %v, want %v", tt.name, got, tt.want)
		}
	}
}
