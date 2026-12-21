package plugin

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	tokenSecretName = "GOLEM_TOKEN"
	fromSourceFlag  = "--from-source"
)

func TestRunTokenHint(t *testing.T) {
	tests := []struct {
		name     string
		inCI     string
		notFound bool
		want     bool
	}{
		{name: "not found in CI", inCI: "true", notFound: true, want: true},
		{name: "not found outside CI", notFound: true},
		{name: "another failure in CI", inCI: "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envGitHubActions, tt.inCI)
			got := runTokenHint(ownRepo, tt.notFound)
			if (got != "") != tt.want {
				t.Fatalf("runTokenHint() = %q, want a hint: %v", got, tt.want)
			}
			if tt.want && (!strings.Contains(got, tokenSecretName) || !strings.Contains(got, ownRepo)) {
				t.Errorf("runTokenHint() = %q, want it to name the secret and the repo", got)
			}
		})
	}
}

// TestInstallByName_RepoTheTokenCannotRead covers both tracks end to end: in a
// GitHub Actions run a 404 names the token, and elsewhere the hint is as it was.
func TestInstallByName_RepoTheTokenCannotRead(t *testing.T) {
	const notFound = "gh: Not Found (HTTP 404)"
	const forbidden = "gh: Forbidden (HTTP 403)"
	tests := []struct {
		name    string
		plugin  string
		inCI    string
		reply   string
		want    []string
		wantNot []string
	}{
		{name: "own track in CI", plugin: ownName, inCI: "true", reply: notFound,
			want: []string{notFound, tokenSecretName, ownRepo}, wantNot: []string{fromSourceFlag}},
		{name: "own track outside CI", plugin: ownName, reply: notFound,
			want: []string{notFound, fromSourceFlag}, wantNot: []string{tokenSecretName}},
		{name: "own track, another failure in CI", plugin: ownName, inCI: "true", reply: forbidden,
			want: []string{forbidden, fromSourceFlag}, wantNot: []string{tokenSecretName}},
		{name: "core track in CI", plugin: pluginManagerName, inCI: "true", reply: notFound,
			want: []string{notFound, tokenSecretName}},
		{name: "core track outside CI", plugin: pluginManagerName, reply: notFound,
			want: []string{notFound}, wantNot: []string{tokenSecretName}},
		{name: "core track, another failure in CI", plugin: pluginManagerName, inCI: "true", reply: forbidden,
			want: []string{forbidden}, wantNot: []string{tokenSecretName}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv(envGitHubActions, tt.inCI)
			stubRunCommand(t, func(name string, _ ...string) ([]byte, error) {
				if name != "gh" {
					return nil, fmt.Errorf("unexpected command %s", name)
				}
				return []byte(tt.reply), errors.New("exit status 1")
			})

			_, err := Install(tt.plugin, t.TempDir(), InstallOpts{CLIVersion: "5.1.0"})

			if !errors.Is(err, ErrDownloadFailed) {
				t.Fatalf("Install(%s) error = %v, want %v", tt.plugin, err, ErrDownloadFailed)
			}
			assertErrParts(t, err, tt.want)
			for _, part := range tt.wantNot {
				if strings.Contains(err.Error(), part) {
					t.Errorf("error %q holds %q", err, part)
				}
			}
		})
	}
}
