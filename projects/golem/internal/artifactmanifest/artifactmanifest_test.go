package artifactmanifest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRead(t *testing.T) {
	tests := []struct {
		name, content string
		want          []string
		wantErr       bool
	}{
		{"entries", `{"version":1,"entries":["app","dist"]}`, []string{"app", "dist"}, false},
		{"nothing recorded", `{"version":1,"entries":[]}`, []string{}, false},
		{"not JSON", `{not json`, nil, true},
		{"other version", `{"version":2,"entries":["app"]}`, nil, true},
		{"no entries key", `{"version":1}`, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := Read(dir)
			if (err != nil) != tt.wantErr || !slices.Equal(got.Entries, tt.want) {
				t.Errorf("Read() = %v, %v; want %v, error %v", got.Entries, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestReadMissing(t *testing.T) {
	if _, err := Read(t.TempDir()); !os.IsNotExist(err) {
		t.Errorf("Read() error = %v, want not-exist", err)
	}
}
