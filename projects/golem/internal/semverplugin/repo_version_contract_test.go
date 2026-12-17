package semverplugin

import (
	"strings"
	"testing"
)

// TestParseRepoVersion_IsReleaseMustBeExplicit is the regression test for the
// release-stream control collapsing to a default.
//
// is_release selects the publish stream: release repositories
// (helm-release-local, bin-release-local, the release docker remote) versus
// their prerelease counterparts. Golem does not compute it — the semver plugin
// does, and Golem reads it.
//
// Decoded into a plain bool, four distinct broken payloads all produced
// IsRelease=false, indistinguishable from a legitimate prerelease: the field
// absent, the field null, the field renamed by a contract change, and the
// field simply not emitted. A genuine release would then have been published
// to the prerelease stream with no error raised anywhere.
//
// Each case below must be rejected, and the rejection must name is_release so
// the operator knows the release decision — not some unrelated field — is what
// could not be determined.
func TestParseRepoVersion_IsReleaseMustBeExplicit(t *testing.T) {
	tests := []struct {
		name   string
		stdout string
	}{
		{
			name:   "field absent",
			stdout: `{"version_tag":"1.2.3","base_version":"1.2.3"}`,
		},
		{
			name:   "field explicitly null",
			stdout: `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":null}`,
		},
		{
			name:   "field renamed by contract drift",
			stdout: `{"version_tag":"1.2.3","base_version":"1.2.3","isRelease":true}`,
		},
		{
			name:   "only the fields the plugin adds, none Golem consumes",
			stdout: `{"version_tag":"1.2.3","base_version":"1.2.3","major":1,"minor":2,"patch":3}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRepoVersion([]byte(tt.stdout))
			if err == nil {
				t.Fatalf("parseRepoVersion(%s) returned IsRelease=%v with no error; "+
					"a missing release flag is indistinguishable from a prerelease",
					tt.stdout, got.IsRelease)
			}
			if !strings.Contains(err.Error(), "is_release") {
				t.Errorf("error must name the undetermined field, got: %v", err)
			}
		})
	}
}

// TestParseRepoVersion_ExplicitValuesAreHonoured is the counterpart: requiring
// the field must not change what an explicit value means.
//
// Without this, "reject when absent" could be satisfied by rejecting or
// defaulting everything, and the release stream would be decided by the fix
// rather than by the plugin.
func TestParseRepoVersion_ExplicitValuesAreHonoured(t *testing.T) {
	tests := []struct {
		name   string
		stdout string
		want   bool
	}{
		{
			name:   "explicit true selects the release stream",
			stdout: `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`,
			want:   true,
		},
		{
			name:   "explicit false selects the prerelease stream",
			stdout: `{"version_tag":"1.2.3-alpha.5.h3b51683d","base_version":"1.2.3","is_release":false}`,
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRepoVersion([]byte(tt.stdout))
			if err != nil {
				t.Fatalf("parseRepoVersion() error = %v", err)
			}
			if got.IsRelease != tt.want {
				t.Errorf("IsRelease = %v, want %v", got.IsRelease, tt.want)
			}
		})
	}
}

// TestParseRepoVersion_BaseVersionMustBePresent covers the same silent-default
// class on base_version, which is used to build image tags. An empty value
// produces malformed tags rather than an error, and version_tag was already
// validated this way, so the two are now consistent.
func TestParseRepoVersion_BaseVersionMustBePresent(t *testing.T) {
	_, err := parseRepoVersion([]byte(`{"version_tag":"1.2.3","is_release":true}`))
	if err == nil {
		t.Fatal("expected a missing base_version to be rejected")
	}
	if !strings.Contains(err.Error(), "base_version") {
		t.Errorf("error must name base_version, got: %v", err)
	}
}

// TestParseRepoVersion_RejectionOrderNamesTheFirstMissingField ensures the
// three required-field checks report the field that is actually missing rather
// than whichever check happens to run first.
func TestParseRepoVersion_RejectionOrderNamesTheFirstMissingField(t *testing.T) {
	tests := []struct {
		name    string
		stdout  string
		wantSub string
	}{
		{
			name:    "no fields at all reports version_tag",
			stdout:  `{}`,
			wantSub: "version_tag",
		},
		{
			name:    "version_tag present, base_version missing",
			stdout:  `{"version_tag":"1.2.3","is_release":false}`,
			wantSub: "base_version",
		},
		{
			name:    "version_tag and base_version present, is_release missing",
			stdout:  `{"version_tag":"1.2.3","base_version":"1.2.3"}`,
			wantSub: "is_release",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseRepoVersion([]byte(tt.stdout))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("expected the error to name %q, got: %v", tt.wantSub, err)
			}
		})
	}
}

// TestParseRepoVersion_WrongTypeIsStillRejected confirms the pointer change
// did not widen what is accepted: a non-boolean is_release must still fail to
// decode rather than becoming nil and being mistaken for an absent field.
func TestParseRepoVersion_WrongTypeIsStillRejected(t *testing.T) {
	tests := []string{
		`{"version_tag":"1.2.3","base_version":"1.2.3","is_release":"true"}`,
		`{"version_tag":"1.2.3","base_version":"1.2.3","is_release":1}`,
	}

	for _, stdout := range tests {
		t.Run(stdout, func(t *testing.T) {
			if _, err := parseRepoVersion([]byte(stdout)); err == nil {
				t.Fatalf("parseRepoVersion(%s) accepted a non-boolean is_release", stdout)
			}
		})
	}
}
