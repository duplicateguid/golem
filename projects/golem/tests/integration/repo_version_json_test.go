//go:build integration && linux

package integration

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// `gol repo-version --json` is a machine-read contract: CI pipes its stdout
// into jq to derive version.env, and the vendored pr-checks actions read it to
// decide whether a version bump is required.
//
// It used to be an unexamined passthrough of the wrapped tool's stdout, so a
// contaminated payload was indistinguishable from a valid one at the producer.
// A downstream `jq -r` in a command substitution prints nothing and cannot fail
// the step, so a broken payload once produced a version.env of three empty
// values and nothing noticed until a release was cut with an empty tag.
//
// These cases mirror the reproduction table in that issue, driving the real
// binary against a stand-in plugin rather than a Go-level seam, so what is
// measured is what a CI job would actually observe.

// installPayloadStub installs, in the fixture at dir, a semver plugin whose
// `repo-version` writes stdout verbatim and exits with code, in place of the
// framework's default stand-in.
func installPayloadStub(t *testing.T, dir, stdout string, code int) {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "repo-version" ]; then
  printf '%%s' %q
  exit %d
fi
printf 'semver stand-in: unexpected command %%s\n' "$1" >&2
exit 64
`, stdout, code)
	installSemverStub(t, filepath.Join(dir, ".golem"), script)
}

// TestRepoVersionJSONValidatesBeforeEmitting covers the producer-side guard
// end-to-end.
//
// The valid row is the control: it proves the command still works and that the
// rejections below are not simply a broken command failing everything.
func TestRepoVersionJSONValidatesBeforeEmitting(t *testing.T) {
	t.Parallel()

	const valid = `{"version_tag":"1.2.3-alpha.1.habc","base_version":"1.2.3","is_release":false}`

	tests := []struct {
		name       string
		stdout     string
		pluginExit int
		wantExit   int
		wantStdout string
		wantErrSub string
	}{
		{
			name:       "valid payload is emitted unchanged",
			stdout:     valid,
			wantExit:   0,
			wantStdout: valid,
		},
		{
			// The payload that cut a release with an empty tag.
			name:       "all-empty fields are rejected",
			stdout:     `{"version_tag":"","base_version":"","is_release":false}`,
			wantExit:   1,
			wantErrSub: "no version_tag",
		},
		{
			name:       "missing is_release is rejected",
			stdout:     `{"version_tag":"1.2.3","base_version":"1.2.3"}`,
			wantExit:   1,
			wantErrSub: "no is_release",
		},
		{
			// Narration leaking onto stdout is the contamination that actually
			// happened, from Golem's own drift check.
			name:       "narration prepended to the payload is rejected",
			stdout:     "Task 'build' already exists, skipping\n" + valid,
			wantExit:   1,
			wantErrSub: "did not emit a usable version payload",
		},
		{
			name:       "HTML from a proxy is rejected",
			stdout:     "<html><head><title>502 Bad Gateway</title></head></html>",
			wantExit:   1,
			wantErrSub: "did not emit a usable version payload",
		},
		{
			name:       "empty stdout is rejected",
			stdout:     "",
			wantExit:   1,
			wantErrSub: "did not emit a usable version payload",
		},
		{
			// The plugin's own failure is its own answer: the exit code is
			// propagated and the output is not re-judged as a bad payload.
			name:       "plugin failure propagates its exit code verbatim",
			stdout:     "",
			pluginExit: 3,
			wantExit:   3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fix := repoFixture{versionYAML: "major: 1\nminor: 2\npatch: 3\n"}
			dir := fix.scaffold(t)
			installPayloadStub(t, dir, tt.stdout, tt.pluginExit)

			out, code := runGolemWithStubs(t, dir, nil, "repo-version", "--json")

			assertExitCode(t, code, tt.wantExit)

			if tt.wantStdout != "" && !strings.Contains(out, tt.wantStdout) {
				t.Errorf("stdout did not carry the payload verbatim; want %q in\n%s", tt.wantStdout, out)
			}
			// The error box wraps its text, so match on the unwrapped words.
			if tt.wantErrSub != "" && !strings.Contains(strings.Join(strings.Fields(out), " "), tt.wantErrSub) {
				t.Errorf("output did not name the specific defect; want %q in\n%s", tt.wantErrSub, out)
			}
		})
	}
}

// TestRepoVersionJSONSatisfiesTheCIGuard parses what golem emits with the same
// field-and-type requirements the build_golem.yml jq expression applies.
//
// This is the consumer half of the contract. The producer guard and the CI guard
// are written in different languages against the same payload, and a change to
// either that the other does not track is exactly the drift that this pins.
func TestRepoVersionJSONSatisfiesTheCIGuard(t *testing.T) {
	t.Parallel()

	const payload = `{"version_tag":"5.0.4-alpha.1.habc","base_version":"5.0.4","is_release":false}`

	fix := repoFixture{versionYAML: "major: 5\nminor: 0\npatch: 4\n"}
	dir := fix.scaffold(t)
	installPayloadStub(t, dir, payload, 0)

	out, code := runGolemWithStubs(t, dir, nil, "repo-version", "--json")
	assertExitCode(t, code, 0)

	jsonText := extractJSONObject(t, out)

	// Mirrors: (.version_tag | type) == "string" and (.version_tag | length) > 0
	// and the same for base_version, and (.is_release | type) == "boolean".
	var got struct {
		VersionTag  *string `json:"version_tag"`
		BaseVersion *string `json:"base_version"`
		IsRelease   *bool   `json:"is_release"`
	}
	if err := json.Unmarshal([]byte(jsonText), &got); err != nil {
		t.Fatalf("the CI guard would reject this payload: %v\npayload: %s", err, jsonText)
	}
	if got.VersionTag == nil || *got.VersionTag == "" {
		t.Error("version_tag must be a non-empty string, as the CI guard requires")
	}
	if got.BaseVersion == nil || *got.BaseVersion == "" {
		t.Error("base_version must be a non-empty string, as the CI guard requires")
	}
	if got.IsRelease == nil {
		t.Error("is_release must be a boolean, as the CI guard requires")
	}
}

// extractJSONObject pulls the JSON object out of a run's combined output.
//
// stdout and stderr share a buffer in this harness, and golem writes a version
// banner, so the object is located rather than assumed to be the whole text. It
// fails loudly when no object is present, because "found nothing" must not be
// mistaken for "found something valid".
func extractJSONObject(t *testing.T, out string) string {
	t.Helper()
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	if start < 0 || end < start {
		t.Fatalf("no JSON object in output:\n%s", out)
	}
	return out[start : end+1]
}
