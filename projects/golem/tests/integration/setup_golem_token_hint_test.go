//go:build integration && linux

package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

// A "not found" from the golem repository in a GitHub Actions run means the
// run token cannot read it, and the script says so. Elsewhere, and for any
// other failure, it keeps its general token hint.
func TestSetupGolemNotFoundHint(t *testing.T) {
	const (
		runTokenHint = "set the GOLEM_TOKEN secret"
		notFound     = "gh: Not Found (HTTP 404)"
		noRelease    = "release not found"
		forbidden    = "gh: Forbidden (HTTP 403)"
		listStep     = "FAKE_GH_API_FAIL"
		downloadStep = "FAKE_GH_DOWNLOAD_FAIL"
	)
	cases := []struct {
		name    string
		failing string
		version string
		inCI    string
		stderr  string
		want    string
		wantNot string
	}{
		{name: "listing not found in CI", failing: listStep, version: "1-latest", inCI: "true", stderr: notFound,
			want: runTokenHint, wantNot: tokenHint},
		{name: "listing not found outside CI", failing: listStep, version: "1-latest", stderr: notFound,
			want: tokenHint, wantNot: runTokenHint},
		{name: "listing forbidden in CI", failing: listStep, version: "1-latest", inCI: "true", stderr: forbidden,
			want: tokenHint, wantNot: runTokenHint},
		{name: "download not found in CI", failing: downloadStep, version: "1.0.0", inCI: "true", stderr: noRelease,
			want: runTokenHint, wantNot: tokenHint},
		{name: "download not found outside CI", failing: downloadStep, version: "1.0.0", stderr: noRelease,
			want: tokenHint, wantNot: runTokenHint},
		{name: "download forbidden in CI", failing: downloadStep, version: "1.0.0", inCI: "true", stderr: forbidden,
			want: tokenHint, wantNot: runTokenHint},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.env["SOURCE"] = sourceRelease
			s.env["VERSION"] = tc.version
			s.env["GOLEM_REPO"] = "example/golem"
			s.env["INSTALL_DIR"] = filepath.Join(s.dir, "install")
			s.env["GITHUB_ACTIONS"] = tc.inCI
			s.env["FAKE_GH_STDERR"] = tc.stderr
			s.env[tc.failing] = "1"

			run := s.run(setupGolemDir, setupGolemSh, "install")

			requireFailure(t, run, tc.want)
			if strings.Contains(run.out, tc.wantNot) {
				t.Errorf("output holds %q:\n%s", tc.wantNot, run.out)
			}
			if !strings.Contains(run.out, tc.stderr) {
				t.Errorf("gh's own message %q is not in the log:\n%s", tc.stderr, run.out)
			}
		})
	}
}
