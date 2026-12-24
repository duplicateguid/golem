package generators

import "testing"

func withStubbedOriginRemote(t *testing.T, url string) {
	t.Helper()
	prev := originRemoteURLFn
	originRemoteURLFn = func(string) string { return url }
	t.Cleanup(func() { originRemoteURLFn = prev })
}

func TestOwnerFromRemote(t *testing.T) {
	const owner = "acme"
	tests := []struct {
		name   string
		remote string
		want   string
	}{
		{name: "https", remote: "https://github.com/acme/app.git", want: owner},
		{name: "https trailing slash", remote: "https://github.com/acme/app.git/", want: owner},
		{name: "scp", remote: "git@github.com:acme/app.git", want: owner},
		{name: "ssh URL with port", remote: "ssh://git@github.com:22/acme/app", want: owner},
		{name: "nested group", remote: "https://gitlab.example.com/top/acme/app", want: owner},
		{name: "no remote", remote: ""},
		{name: "repository at host root", remote: "https://example.com/app.git"},
		{name: "scp without owner", remote: "git@example.com:app.git"},
		{name: "local path", remote: "/srv/git/app.git"},
		{name: "relative path", remote: "../mirrors/app"},
		{name: "file URL", remote: "file:///srv/git/app.git"},
		{name: "bare name", remote: "app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ownerFromRemote(tt.remote); got != tt.want {
				t.Errorf("ownerFromRemote(%q) = %q, want %q", tt.remote, got, tt.want)
			}
		})
	}
}
