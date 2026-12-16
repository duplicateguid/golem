package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestMain makes every subprocess seam fail closed for the whole package: a
// test that reaches one without stubbing it would otherwise run the real `gh`
// (network, credentials, a live attestation lookup), the real `sudo`, or a
// downloaded binary.
func TestMain(m *testing.M) {
	runCommand = func(name string, args ...string) ([]byte, error) {
		return nil, fmt.Errorf("runCommand is not stubbed in this test: %s %s", name, strings.Join(args, " "))
	}
	runCompletionCommand = func(name string, args ...string) ([]byte, error) {
		return nil, fmt.Errorf("runCompletionCommand is not stubbed in this test: %s %s", name, strings.Join(args, " "))
	}
	runGh = func(args ...string) ([]byte, error) {
		return nil, fmt.Errorf("runGh is not stubbed in this test: gh %s", strings.Join(args, " "))
	}
	runCommandPassthrough = func(name string, args ...string) error {
		return fmt.Errorf("runCommandPassthrough is not stubbed in this test: %s %s", name, strings.Join(args, " "))
	}
	runStagedVersion = func(path string) ([]byte, error) {
		return nil, fmt.Errorf("runStagedVersion is not stubbed in this test: %s version", path)
	}
	os.Exit(m.Run())
}

const (
	publishedContent = "the binary publish_release.yml attested"
	windowsContent   = "the gol.exe publish_release.yml attested"
	olderContent     = "an older release's attested binary"
	tamperedContent  = "a binary nobody attested"

	// releaseTag is the release under test; releaseCommitSHA is the commit
	// its tag points at.
	releaseTag       = "5.1.0"
	releaseCommitSHA = "7b7e76657deb1a6542b6d9514cfd8bdc8a5b1f12"
	olderTag         = "5.0.9"
	olderCommitSHA   = "df5bc401c1a2eaa67be2c23155f721548ebcc1c6"
)

// reportedVersions is what each attested fixture binary prints for
// `gol version`: the version compiled into it.
var reportedVersions = map[string]string{
	digestOf(publishedContent): releaseTag,
	digestOf(windowsContent):   releaseTag,
	digestOf(olderContent):     olderTag,
}

func digestOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// certificate is the signer identity a fake attestation reports.
type certificate struct {
	SAN, RepoURI, Ref, Commit string
}

// releaseCert is the identity of a genuine attestation for the release under
// test.
var releaseCert = certificate{SAN: attestationSignerIdentity, RepoURI: attestationSourceRepoURI, Ref: attestationSourceRef, Commit: releaseCommitSHA}

// subject is one named artifact an attestation covers.
type subject struct {
	name, content string
}

// releaseSubjects is what publish_release.yml attests in one statement: every
// platform's binary.
var releaseSubjects = []subject{{"gol", publishedContent}, {"gol.exe", windowsContent}}

// attestationJSON renders the shape of `gh attestation verify --format json`
// for one attestation over subjects, signed by cert.
func attestationJSON(t *testing.T, cert certificate, subjects ...subject) []byte {
	t.Helper()
	entries := make([]map[string]any, 0, len(subjects))
	for _, s := range subjects {
		entries = append(entries, map[string]any{"name": s.name, "digest": map[string]string{"sha256": digestOf(s.content)}})
	}
	out, err := json.Marshal([]map[string]any{{
		"verificationResult": map[string]any{
			"signature": map[string]any{"certificate": map[string]any{
				"subjectAlternativeName": cert.SAN,
				"sourceRepositoryURI":    cert.RepoURI,
				"sourceRepositoryRef":    cert.Ref,
				"sourceRepositoryDigest": cert.Commit,
			}},
			"statement": map[string]any{"subject": entries},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// fakeGhAttestation stubs runGh with a faithful stand-in for gh, and the
// downloaded binary's `version` probe. For `gh attestation verify` it hashes the
// file it is given and, like gh, returns the whole attestation whose subjects
// include that digest, signed by cert; any other file gets gh's 404. Every
// release tag resolves to releaseCommitSHA, and each fixture binary reports
// its compiled-in version from reportedVersions. So the tests exercise real
// digests rather than a canned verdict.
func fakeGhAttestation(t *testing.T, cert certificate, subjects ...subject) {
	t.Helper()
	fakeGhRelease(t, releaseCommitSHA, cert, subjects...)
}

// fakeGhRelease is fakeGhAttestation with the tag resolving to tagCommit.
func fakeGhRelease(t *testing.T, tagCommit string, cert certificate, subjects ...subject) {
	t.Helper()
	runStagedVersionStub(t, func(path string) ([]byte, error) {
		digest, err := fileSHA256(path)
		if err != nil {
			return nil, err
		}
		return []byte(reportedVersions[digest] + "\n"), nil
	})
	runGhStub(t, func(args ...string) ([]byte, error) {
		switch {
		case reflect.DeepEqual(args, []string{"--version"}):
			return []byte("gh version 2.98.0 (2026-08-20)\nhttps://github.com/cli/cli/releases/tag/v2.98.0\n"), nil
		case args[0] == "api":
			return fakeGhAPI(args[1], tagCommit, subjects)
		}
		path := args[2]
		if !reflect.DeepEqual(args, attestationVerifyArgs(path)) {
			return nil, errors.New("unexpected argv: " + strings.Join(args, " "))
		}
		digest, err := fileSHA256(path)
		if err != nil {
			return nil, fmt.Errorf("Error: failed to open local artifact: %w (exit status 1)", err)
		}
		for _, s := range subjects {
			if digestOf(s.content) == digest {
				return attestationJSON(t, cert, subjects...), nil
			}
		}
		return nil, fmt.Errorf("Error: HTTP 404: Not Found (attestations/sha256:%s) (exit status 1)", digest)
	})
}

// fakeGhAPI answers the `gh api` calls verification makes for a public
// repository: the tag's commit, the attestations GitHub holds for a digest (a
// 404 when there are none), and the repository's visibility.
func fakeGhAPI(endpoint, tagCommit string, subjects []subject) ([]byte, error) {
	switch {
	case endpoint == reposPrefix+repo:
		return []byte("false\n"), nil
	case strings.Contains(endpoint, "/attestations/sha256:"):
		for _, s := range subjects {
			if strings.HasSuffix(endpoint, digestOf(s.content)) {
				return []byte("1\n"), nil
			}
		}
		return nil, errors.New("gh: Not Found (HTTP 404) (exit status 1)")
	}
	return []byte(tagCommit + "\n"), nil
}

func runStagedVersionStub(t *testing.T, fn func(string) ([]byte, error)) {
	t.Helper()
	orig := runStagedVersion
	runStagedVersion = fn
	t.Cleanup(func() { runStagedVersion = orig })
}

func runGhStub(t *testing.T, fn func(...string) ([]byte, error)) {
	t.Helper()
	orig := runGh
	runGh = fn
	t.Cleanup(func() { runGh = orig })
}

// attestEverything stands verification down for tests about the surrounding
// install mechanics, which stub the download without writing a real file.
func attestEverything(t *testing.T) {
	t.Helper()
	origAsset, origVersion := verifyAsset, verifyVersion
	verifyAsset = func(string, string) error { return nil }
	verifyVersion = func(string, string) error { return nil }
	t.Cleanup(func() { verifyAsset, verifyVersion = origAsset, origVersion })
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	return writeNamedFile(t, "gol", content)
}

func writeNamedFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAttestationVerifyArgs_PinsTheReleaseIdentity(t *testing.T) {
	got := attestationVerifyArgs("/tmp/x/golem")
	want := []string{
		"attestation", "verify", "/tmp/x/golem",
		"--repo", "duplicateguid/golem",
		"--cert-identity", "https://github.com/duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/main",
		"--predicate-type", "https://slsa.dev/provenance/v1",
		"--format", "json",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
}

func TestVerifyReleaseAsset(t *testing.T) {
	tests := []struct {
		name     string
		cert     certificate
		attested []subject
		// file is the downloaded asset name; content is written to it, and a
		// nil content means no file.
		file      string
		content   *string
		wantInErr []string
	}{
		{
			name:     "linux binary matches the release attestation",
			cert:     releaseCert,
			attested: releaseSubjects,
			file:     "gol",
			content:  ptr(publishedContent),
		},
		{
			name:     "windows binary matches the release attestation",
			cert:     releaseCert,
			attested: releaseSubjects,
			file:     "gol.exe",
			content:  ptr(windowsContent),
		},
		{
			name:      "substituted binary has no attestation",
			cert:      releaseCert,
			attested:  releaseSubjects,
			file:      "gol",
			content:   ptr(tamperedContent),
			wantInErr: []string{"sha256:" + digestOf(tamperedContent), "HTTP 404"},
		},
		{
			name:      "truncated download has no attestation",
			cert:      releaseCert,
			attested:  releaseSubjects,
			file:      "gol",
			content:   ptr(publishedContent[:10]),
			wantInErr: []string{"sha256:" + digestOf(publishedContent[:10]), "HTTP 404"},
		},
		{
			// Both platforms share one attestation, so gh accepts the swap.
			name:      "attested windows binary under the linux asset name",
			cert:      releaseCert,
			attested:  releaseSubjects,
			file:      "gol",
			content:   ptr(windowsContent),
			wantInErr: []string{"none signed by", "for gol with sha256:" + digestOf(windowsContent)},
		},
		{
			// An older release's genuinely attested binary replayed into this
			// release: right signer, wrong build commit.
			name:      "older release binary replayed into this release",
			cert:      certificate{SAN: attestationSignerIdentity, RepoURI: attestationSourceRepoURI, Ref: attestationSourceRef, Commit: olderCommitSHA},
			attested:  []subject{{"gol", olderContent}},
			file:      "gol",
			content:   ptr(olderContent),
			wantInErr: []string{"none signed by", "at commit " + releaseCommitSHA},
		},
		{
			name:      "release carries no attestation at all",
			cert:      releaseCert,
			file:      "gol",
			content:   ptr(publishedContent),
			wantInErr: []string{"sha256:" + digestOf(publishedContent), "carry no attestation"},
		},
		{
			name:      "missing download",
			cert:      releaseCert,
			attested:  releaseSubjects,
			file:      "gol",
			wantInErr: []string{"an unreadable file", "failed to open local artifact"},
		},
		{
			// GHSA-4mq3-hpgx-9cx8: gh 2.68-2.101 accepted this for --source-ref.
			name:      "case-variant source ref is refused even when gh accepts it",
			cert:      certificate{SAN: attestationSignerIdentity, RepoURI: attestationSourceRepoURI, Ref: "refs/heads/Main", Commit: releaseCommitSHA},
			attested:  releaseSubjects,
			file:      "gol",
			content:   ptr(publishedContent),
			wantInErr: []string{"none signed by"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeGhAttestation(t, tt.cert, tt.attested...)
			path := filepath.Join(t.TempDir(), tt.file)
			if tt.content != nil {
				path = writeNamedFile(t, tt.file, *tt.content)
			}

			err := verifyReleaseAsset(releaseTag, path)
			if tt.wantInErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			assertVerificationError(t, err, tt.wantInErr)
		})
	}
}

// TestVerifyReportedVersion_IsAVerificationFailure pins that a version
// mismatch is reported like every other rejection.
func TestVerifyReportedVersion_IsAVerificationFailure(t *testing.T) {
	runStagedVersionStub(t, func(string) ([]byte, error) { return []byte(olderTag + "\n"), nil })

	err := verifyReportedVersion(releaseTag, writeFile(t, olderContent))

	assertVerificationError(t, err, []string{`the downloaded binary reports version "` + olderTag + `", not the requested release ` + releaseTag})
}

// TestCheckReportedVersion pins the version probe of a verified binary.
func TestCheckReportedVersion(t *testing.T) {
	tests := []struct {
		name     string
		out      string
		probeErr error
		wantErr  string
	}{
		{name: "matching version", out: releaseTag + "\n"},
		{name: "different version", out: olderTag + "\n", wantErr: `reports version "` + olderTag + `"`},
		{name: "prefix of the requested version", out: "5.1", wantErr: `reports version "5.1"`},
		{name: "empty output", out: "", wantErr: `reports version ""`},
		{name: "binary cannot run", probeErr: errors.New("exec format error"), wantErr: "could not run the downloaded binary to read its version: exec format error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, publishedContent)
			probed := ""
			runStagedVersionStub(t, func(p string) ([]byte, error) {
				probed = p
				return []byte(tt.out), tt.probeErr
			})

			err := checkReportedVersion(releaseTag, path)

			if probed != path {
				t.Errorf("probed %q, want %q", probed, path)
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestDefaultRunStagedVersion runs the real probe against a stand-in binary,
// pinning its argv, working directory, preflight bypass and stderr handling.
func TestDefaultRunStagedVersion(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("uses a shell-script stand-in for the binary")
	}
	tests := []struct {
		name       string
		script     string
		wantOut    string
		wantErrSub string
	}{
		{
			name:    "argv, directory and preflight bypass",
			script:  `printf '%s|%s|%s\n' "$*" "$(pwd -P)" "$GOLEM_SKIP_PREFLIGHT"; echo noise >&2`,
			wantOut: "version|{dir}|1\n",
		},
		{name: "failure carries stderr", script: "echo 'boom' >&2; exit 2", wantErrSub: "boom (exit status 2)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "gol")
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			out, err := defaultRunStagedVersion(path)

			if tt.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if want := strings.ReplaceAll(tt.wantOut, "{dir}", dir); string(out) != want {
				t.Errorf("stdout = %q, want %q", out, want)
			}
		})
	}
}

// TestReleaseCommit pins how a release tag is resolved to the commit its
// attestation must have been built from.
func TestReleaseCommit(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		err     error
		want    string
		wantErr string
	}{
		{name: "full commit SHA", out: releaseCommitSHA + "\n", want: releaseCommitSHA},
		{name: "lookup failure", err: errors.New("HTTP 404: Not Found (exit status 1)"), wantErr: "could not resolve release tag 5.1.0 to a commit: HTTP 404"},
		{name: "not a commit SHA", out: "null\n", wantErr: `resolved to "null", not a commit SHA`},
		{name: "abbreviated SHA", out: releaseCommitSHA[:12], wantErr: "not a commit SHA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			runGhStub(t, func(args ...string) ([]byte, error) {
				gotArgs = args
				return []byte(tt.out), tt.err
			})

			got, err := releaseCommit("5.1.0")

			if want := []string{"api", "repos/duplicateguid/golem/commits/5.1.0", "--jq", ".sha"}; !reflect.DeepEqual(gotArgs, want) {
				t.Errorf("argv = %q, want %q", gotArgs, want)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("releaseCommit = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestReleaseCommit_EscapesTheTag(t *testing.T) {
	var gotArgs []string
	runGhStub(t, func(args ...string) ([]byte, error) {
		gotArgs = args
		return []byte(releaseCommitSHA), nil
	})

	if _, err := releaseCommit("../../x?y"); err != nil {
		t.Fatal(err)
	}
	if want := "repos/duplicateguid/golem/commits/..%2F..%2Fx%3Fy"; gotArgs[1] != want {
		t.Errorf("endpoint = %q, want %q", gotArgs[1], want)
	}
}

// assertVerificationError checks the rejection is typed and states both what
// was expected and what was received.
func assertVerificationError(t *testing.T, err error, wantInErr []string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected a verification error, got nil")
	}
	if !errors.Is(err, ErrVerificationFailed) {
		t.Errorf("error does not wrap ErrVerificationFailed: %v", err)
	}
	want := append([]string{
		"expected: a GitHub build-provenance attestation signed by " + attestationSignerIdentity,
		"received: ",
	}, wantInErr...)
	for _, s := range want {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error missing %q:\n%v", s, err)
		}
	}
}

// TestCheckVerifiedIdentity pins the exact-match policy applied to gh's
// verdict, independently of how any gh version matches its own flags.
func TestCheckVerifiedIdentity(t *testing.T) {
	want := releaseAsset{name: "gol", digest: digestOf(publishedContent), commit: releaseCommitSHA}
	legacySAN := []byte(`[{"verificationResult":{"signature":{"certificate":{` +
		`"subjectAlternativeName":{"type":"URI","value":"` + attestationSignerIdentity + `"},` +
		`"sourceRepositoryURI":"` + attestationSourceRepoURI + `","sourceRepositoryRef":"` + attestationSourceRef + `",` +
		`"sourceRepositoryDigest":"` + releaseCommitSHA + `"}},` +
		`"statement":{"subject":[{"name":"gol","digest":{"sha256":"` + want.digest + `"}}]}}}]`)
	withCert := func(mutate func(*certificate)) certificate {
		c := releaseCert
		mutate(&c)
		return c
	}
	published := subject{"gol", publishedContent}
	tests := []struct {
		name    string
		out     []byte
		wantErr string
	}{
		{name: "release attestation", out: attestationJSON(t, releaseCert, published)},
		{name: "legacy object-encoded SAN", out: legacySAN},
		{name: "one of several subjects", out: attestationJSON(t, releaseCert, releaseSubjects...)},
		{
			name: "other workflow in the repository",
			out: attestationJSON(t, withCert(func(c *certificate) {
				c.SAN = "https://github.com/duplicateguid/golem/.github/workflows/ci.yaml@refs/heads/main"
			}), published),
			wantErr: "none signed by",
		},
		{
			name:    "prefix-extended workflow name",
			out:     attestationJSON(t, withCert(func(c *certificate) { c.SAN += ".evil.yml" }), published),
			wantErr: "none signed by",
		},
		{
			name:    "release workflow on another branch",
			out:     attestationJSON(t, withCert(func(c *certificate) { c.Ref = "refs/heads/v5" }), published),
			wantErr: "none signed by",
		},
		{
			name:    "fork of the repository",
			out:     attestationJSON(t, withCert(func(c *certificate) { c.RepoURI = "https://github.com/someone/golem" }), published),
			wantErr: "none signed by",
		},
		{
			name:    "built from another commit",
			out:     attestationJSON(t, withCert(func(c *certificate) { c.Commit = olderCommitSHA }), published),
			wantErr: "at commit " + releaseCommitSHA,
		},
		{
			name:    "no build commit reported",
			out:     attestationJSON(t, withCert(func(c *certificate) { c.Commit = "" }), published),
			wantErr: "none signed by",
		},
		{name: "right digest under another asset name", out: attestationJSON(t, releaseCert, subject{"gol.exe", publishedContent}), wantErr: "none signed by"},
		{name: "attestation over a different digest", out: attestationJSON(t, releaseCert, subject{"gol", "other"}), wantErr: "none signed by"},
		{name: "no attestations", out: []byte(`[]`), wantErr: "gh verified 0 attestation(s)"},
		{name: "null result", out: []byte(`null`), wantErr: "gh verified 0 attestation(s)"},
		// gh returns every attestation it verified for the digest, and a
		// publish re-run or another workflow attesting the same bytes adds
		// more. Any one genuine attestation is enough, in any position; none
		// is refused however many there are.
		{
			name: "foreign attestation before the genuine one",
			out: concatAttestations(t,
				attestationJSON(t, withCert(func(c *certificate) { c.RepoURI = "https://github.com/someone/golem" }), published),
				attestationJSON(t, releaseCert, published)),
		},
		{
			name: "real foreign gh output before the genuine one",
			out:  concatAttestations(t, realGhOutput(t), attestationJSON(t, releaseCert, published)),
		},
		{
			name: "genuine signer at another commit, then a foreign signer",
			out: concatAttestations(t,
				attestationJSON(t, withCert(func(c *certificate) { c.Commit = olderCommitSHA }), published),
				attestationJSON(t, withCert(func(c *certificate) { c.SAN += ".evil.yml" }), published)),
			wantErr: "gh verified 2 attestation(s), none signed by",
		},
		{
			name: "each identity property satisfied by a different attestation",
			out: concatAttestations(t,
				attestationJSON(t, withCert(func(c *certificate) { c.Commit = olderCommitSHA }), published),
				attestationJSON(t, releaseCert, subject{"gol", "other"})),
			wantErr: "gh verified 2 attestation(s), none signed by",
		},
		{name: "not JSON", out: []byte("Loaded digest sha256:..."), wantErr: "could not parse"},
		{name: "SAN of an unknown type", out: []byte(`[{"verificationResult":{"signature":{"certificate":{"subjectAlternativeName":1}}}}]`), wantErr: "could not parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkVerifiedIdentity(tt.out, want)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// concatAttestations joins several `gh attestation verify --format json`
// arrays into one, the shape gh returns when it verified several.
func concatAttestations(t *testing.T, arrays ...[]byte) []byte {
	t.Helper()
	var all []json.RawMessage
	for _, a := range arrays {
		var part []json.RawMessage
		if err := json.Unmarshal(a, &part); err != nil {
			t.Fatalf("fixture is not a JSON array: %v", err)
		}
		all = append(all, part...)
	}
	out, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The recorded output of a real `gh attestation verify --format json` (gh
// 2.98.0) for cli/cli's v2.98.0 gh_2.98.0_linux_arm64.tar.gz, verified with
// --repo cli/cli --predicate-type https://slsa.dev/provenance/v1. No golem
// release carries an attestation yet, so this is the closest real sample of
// the format: every field name the policy reads comes from gh here, not from
// attestationJSON. The file is not byte-identical to gh's output: three
// characters of its base64 payload are written as JSON escapes, so that no
// chance byte sequence in it spells a retired name. It decodes to the same
// document.
const (
	realGhFixture       = "testdata/gh-attestation-verify-cli-cli-v2.98.0-linux-arm64.json"
	realGhSignerSAN     = "https://github.com/cli/cli/.github/workflows/deployment.yml@refs/heads/trunk"
	realGhRepoURI       = "https://github.com/cli/cli"
	realGhRef           = "refs/heads/trunk"
	realGhCommit        = "a255baf71d13fe5947a4eb7ad521ffd412d64cee"
	realGhSubject       = "gh_2.98.0_linux_arm64.tar.gz"
	realGhSubjectDigest = "cf689084f3a3618f7eae4a2420d335d74626d65f5e594b9828d125d69f800d86"
)

func realGhOutput(t *testing.T) []byte {
	t.Helper()
	out, err := os.ReadFile(realGhFixture)
	if err != nil {
		t.Fatalf("reading recorded gh output: %v", err)
	}
	return out
}

// asGolemRelease rewrites the recorded identity into golem's release
// identity, leaving every other byte of the recorded file as it is.
func asGolemRelease(out []byte) []byte {
	return []byte(strings.NewReplacer(
		realGhSignerSAN, attestationSignerIdentity,
		realGhRepoURI, attestationSourceRepoURI,
		realGhRef, attestationSourceRef,
	).Replace(string(out)))
}

// TestCheckVerifiedIdentity_RealGhOutput runs the policy on real gh output, so
// a field renamed by gh fails here instead of failing every user's update.
func TestCheckVerifiedIdentity_RealGhOutput(t *testing.T) {
	t.Run("decodes the fields the policy reads", func(t *testing.T) {
		var results []verifiedAttestation
		if err := json.Unmarshal(realGhOutput(t), &results); err != nil {
			t.Fatalf("decoding recorded gh output: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("decoded %d attestations, want 1", len(results))
		}
		cert := results[0].VerificationResult.Signature.Certificate
		got := certificate{SAN: string(cert.SubjectAlternativeName), RepoURI: cert.SourceRepositoryURI, Ref: cert.SourceRepositoryRef, Commit: cert.SourceRepositoryDigest}
		if want := (certificate{SAN: realGhSignerSAN, RepoURI: realGhRepoURI, Ref: realGhRef, Commit: realGhCommit}); got != want {
			t.Errorf("certificate = %+v, want %+v", got, want)
		}
		if !hasSubject(results[0], realGhSubject, realGhSubjectDigest) {
			t.Errorf("subjects do not include %s with sha256:%s", realGhSubject, realGhSubjectDigest)
		}
	})

	recorded := releaseAsset{name: realGhSubject, digest: realGhSubjectDigest, commit: realGhCommit}
	tests := []struct {
		name    string
		out     []byte
		want    releaseAsset
		wantErr string
	}{
		{name: "another project's genuine attestation is refused", out: realGhOutput(t), want: recorded, wantErr: "gh verified 1 attestation(s), none signed by"},
		{name: "the release identity is accepted", out: asGolemRelease(realGhOutput(t)), want: recorded},
		{name: "the release identity for another commit is refused", out: asGolemRelease(realGhOutput(t)), want: releaseAsset{name: realGhSubject, digest: realGhSubjectDigest, commit: releaseCommitSHA}, wantErr: "none signed by"},
		{name: "the release identity over another asset's bytes is refused", out: asGolemRelease(realGhOutput(t)), want: releaseAsset{name: realGhSubject, digest: digestOf(tamperedContent), commit: realGhCommit}, wantErr: "none signed by"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkVerifiedIdentity(tt.out, tt.want)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func hasSubject(r verifiedAttestation, name, digest string) bool {
	for _, s := range r.VerificationResult.Statement.Subject {
		if s.Name == name && s.Digest["sha256"] == digest {
			return true
		}
	}
	return false
}

// TestVerifyReleaseAsset_RefusesWhatItCannotBind covers the refusals inside
// verifyReleaseAsset after gh has accepted the download: the release tag
// cannot be resolved to the commit the attestation must name, or the download
// cannot be hashed. Either way the commit binding cannot be checked, and a
// verification that skipped it would accept any release's binary.
func TestVerifyReleaseAsset_RefusesWhatItCannotBind(t *testing.T) {
	tests := []struct {
		name      string
		apiOut    string
		apiErr    error
		vanish    bool
		wantInErr []string
	}{
		{name: "tag lookup fails", apiErr: errors.New("HTTP 502: Bad Gateway (exit status 1)"), wantInErr: []string{"could not resolve release tag " + releaseTag + " to a commit", "HTTP 502"}},
		{name: "tag resolves to no commit", apiOut: "null\n", wantInErr: []string{"release tag " + releaseTag + ` resolved to "null", not a commit SHA`}},
		{name: "download vanishes after gh verified it", apiOut: releaseCommitSHA + "\n", vanish: true, wantInErr: []string{"could not hash the download", "an unreadable file"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeGhAttestation(t, releaseCert, releaseSubjects...)
			genuine := runGh
			runGhStub(t, func(args ...string) ([]byte, error) {
				if args[0] == "api" {
					return []byte(tt.apiOut), tt.apiErr
				}
				out, err := genuine(args...)
				if tt.vanish && args[0] == "attestation" {
					_ = os.Remove(args[2])
				}
				return out, err
			})

			err := verifyReleaseAsset(releaseTag, writeFile(t, publishedContent))

			assertVerificationError(t, err, tt.wantInErr)
		})
	}
}

// TestVerifyReleaseAsset_GhVersionGate pins the up-front gh version check: a
// gh known to be too old is refused before it can crash, and an undeterminable
// version falls through to gh's own fail-closed verdict.
func TestVerifyReleaseAsset_GhVersionGate(t *testing.T) {
	tests := []struct {
		name       string
		version    string
		versionErr error
		wantInErr  []string
		wantVerify bool
	}{
		{name: "too old is refused before verifying", version: "gh version 2.65.0 (2025-01-06)\n", wantInErr: []string{"gh 2.65.0 cannot verify release attestations; upgrade gh to 2.66.0 or later"}},
		{name: "distro build too old", version: "gh version 2.45.0 (2025-07-18 Ubuntu 2.45.0-1ubuntu0.3)\n", wantInErr: []string{"gh 2.45.0 cannot verify"}},
		{name: "minimum is accepted", version: "gh version 2.66.0 (2025-01-20)\n", wantVerify: true},
		{name: "unparseable version defers to gh", version: "something else\n", wantVerify: true},
		{name: "version query failure defers to gh", versionErr: errors.New("exit status 1"), wantVerify: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verified := false
			runGhStub(t, func(args ...string) ([]byte, error) {
				if args[0] == "--version" {
					return []byte(tt.version), tt.versionErr
				}
				verified = true
				return nil, errors.New(`unknown command "attestation" for "gh" (exit status 1)`)
			})

			err := verifyReleaseAsset(releaseTag, writeFile(t, publishedContent))

			if verified != tt.wantVerify {
				t.Errorf("gh attestation verify ran = %t, want %t", verified, tt.wantVerify)
			}
			if tt.wantVerify {
				tt.wantInErr = []string{`unknown command "attestation"`}
			}
			assertVerificationError(t, err, append(tt.wantInErr, "gh "+attestationMinGhVersion+" or later"))
		})
	}
}

// TestDefaultRunGh runs the real seam against a stand-in gh on
// PATH, pinning that stdout is returned alone and stderr becomes the reason.
func TestDefaultRunGh(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("uses a shell-script stand-in for gh")
	}
	tests := []struct {
		name       string
		script     string
		wantOut    string
		wantErrSub string
	}{
		{name: "stdout only, stderr dropped", script: "echo '[]'; echo noise >&2", wantOut: "[]\n"},
		{name: "failure carries stderr", script: "echo 'Error: HTTP 404' >&2; exit 1", wantErrSub: "Error: HTTP 404 (exit status 1)"},
		{name: "failure without stderr", script: "exit 3", wantErrSub: "exit status 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)

			out, err := defaultRunGh("attestation", "verify")
			if tt.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(out) != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out, tt.wantOut)
			}
		})
	}
}

// installCase is one release served to an install path.
type installCase struct {
	name       string
	downloaded string
	// moved serves an older release's genuine binary under the requested tag,
	// with the tag moved to that release's commit.
	moved bool
	// rejectedBy is "" for an accepted update, else "provenance" or "version".
	rejectedBy string
}

var installCases = []installCase{
	{name: "attested binary is installed", downloaded: ownPlatformContent()},
	{name: "substituted binary is refused", downloaded: tamperedContent, rejectedBy: "provenance"},
	{name: "truncated binary is refused", downloaded: publishedContent[:10], rejectedBy: "provenance"},
	{name: "other platform's attested binary is refused", downloaded: otherPlatformContent(), rejectedBy: "provenance"},
	{name: "older release under a moved tag is refused", downloaded: olderContent, moved: true, rejectedBy: "version"},
}

// serve installs the fake gh and version probe for c.
func (c installCase) serve(t *testing.T) {
	t.Helper()
	if !c.moved {
		fakeGhAttestation(t, releaseCert, releaseSubjects...)
		return
	}
	older := releaseCert
	older.Commit = olderCommitSHA
	fakeGhRelease(t, olderCommitSHA, older, subject{binaryPattern(), olderContent})
}

// TestDownloadRelease_RefusesUnverifiedBinary drives the real install paths
// end to end. It is the test that proves verification fires: remove either
// verification call from either path and a rejected case installs the wrong
// binary and fails here.
func TestDownloadRelease_RefusesUnverifiedBinary(t *testing.T) {
	for _, tt := range installCases {
		t.Run("in place/"+tt.name, func(t *testing.T) {
			execPath := fakeInstall(t, t.TempDir())
			stagedDownload(t, tt.downloaded)
			tt.serve(t)
			chmodCalled := false
			stubChmodFile(t, func(string, os.FileMode) error { chmodCalled = true; return nil })

			err := downloadRelease(releaseTag)

			assertInstallOutcome(t, err, tt.rejectedBy != "", execPath, tt.downloaded)
			if tt.rejectedBy == "provenance" && chmodCalled {
				t.Error("a download that failed provenance was made executable")
			}
		})
		t.Run("sudo/"+tt.name, func(t *testing.T) {
			if runtime.GOOS == osWindows {
				t.Skip("sudo path is not used on Windows")
			}
			stubMkdirTemp(t, t.TempDir())
			targetDir := t.TempDir()
			dst := filepath.Join(targetDir, "gol")
			if err := os.WriteFile(dst, []byte("original binary"), 0o755); err != nil {
				t.Fatal(err)
			}
			rec := fakeSudoInstall(t, tt.downloaded)
			tt.serve(t)

			err := downloadReleaseWithSudo(releaseTag, dst, targetDir, "gol")

			assertInstallOutcome(t, err, tt.rejectedBy != "", dst, tt.downloaded)
			assertSudoSequence(t, rec.seq, tt.rejectedBy)
		})
	}
}

// fakeSudoInstall stubs runCommandPassthrough with a stand-in for gh and the
// sudo commands of the system-directory install, acting on real files.
func fakeSudoInstall(t *testing.T, content string) *callRecorder {
	t.Helper()
	rec := &callRecorder{}
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		rec.seq = append(rec.seq, name+" "+args[0])
		if name == "gh" {
			return os.WriteFile(filepath.Join(argValue(args, "-D"), binaryPattern()), []byte(content), 0o644)
		}
		return fakeSudo(args)
	})
	return rec
}

func fakeSudo(args []string) error {
	last, prev := args[len(args)-1], args[len(args)-2]
	switch args[0] {
	case "install":
		b, err := os.ReadFile(prev)
		if err != nil {
			return err
		}
		return os.WriteFile(last, b, 0o755)
	case "mv":
		return os.Rename(prev, last)
	case "rm":
		return os.Remove(last)
	}
	return fmt.Errorf("unexpected sudo %v", args)
}

// assertSudoSequence checks what reached sudo: nothing after a provenance
// rejection, a staged copy that is removed and never moved into place after a
// version rejection, and install then move on success.
func assertSudoSequence(t *testing.T, seq []string, rejectedBy string) {
	t.Helper()
	want := map[string][]string{
		"":           {"gh release", "sudo install", "sudo mv"},
		"provenance": {"gh release"},
		"version":    {"gh release", "sudo install", "sudo rm"},
	}[rejectedBy]
	if !reflect.DeepEqual(seq, want) {
		t.Errorf("commands = %q, want %q", seq, want)
	}
}

// assertInstallOutcome checks that the install path holds the new binary on
// success and the original one, byte for byte, on rejection.
func assertInstallOutcome(t *testing.T, err error, wantErr bool, execPath, downloaded string) {
	t.Helper()
	want := downloaded
	if wantErr {
		assertVerificationError(t, err, []string{"was left untouched and is still runnable"})
		want = "original binary"
	} else if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, readErr := os.ReadFile(execPath)
	if readErr != nil {
		t.Fatalf("installed binary is gone: %v", readErr)
	}
	if string(got) != want {
		t.Errorf("installed binary = %q, want %q", got, want)
	}
	assertNoStagingLeftovers(t, filepath.Dir(execPath))
}

// ownPlatformContent is the attested release binary for the platform the
// tests run on, matching binaryPattern().
func ownPlatformContent() string {
	if runtime.GOOS == osWindows {
		return windowsContent
	}
	return publishedContent
}

// otherPlatformContent is an attested release binary for a different platform.
func otherPlatformContent() string {
	if runtime.GOOS == osWindows {
		return publishedContent
	}
	return windowsContent
}

func ptr(s string) *string { return &s }

func TestDiscardStaged(t *testing.T) {
	tests := []struct {
		name     string
		rmErr    error
		wantNote string
	}{
		{name: "removed", wantNote: ""},
		{name: "removal fails", rmErr: errors.New("sudo: a password is required"), wantNote: "; the rejected copy at /usr/bin/.gol.new could not be removed: sudo: a password is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			stubRunCommandPassthrough(t, func(name string, args ...string) error {
				got = append([]string{name}, args...)
				return tt.rmErr
			})

			note := discardStaged("/usr/bin/.gol.new")

			if want := []string{"sudo", "rm", "-f", "/usr/bin/.gol.new"}; !reflect.DeepEqual(got, want) {
				t.Errorf("argv = %q, want %q", got, want)
			}
			if note != tt.wantNote {
				t.Errorf("note = %q, want %q", note, tt.wantNote)
			}
		})
	}
}

// ghAnswers overrides individual `gh api` endpoints on top of the current
// runGh stub. A nil answer is the given error.
type ghAnswer struct {
	out string
	err error
}

func overrideGhAPI(t *testing.T, answers map[string]ghAnswer) {
	t.Helper()
	next := runGh
	runGhStub(t, func(args ...string) ([]byte, error) {
		if len(args) > 1 && args[0] == "api" {
			for prefix, a := range answers {
				if strings.HasPrefix(args[1], prefix) && (prefix != reposPrefix+repo || args[1] == prefix) {
					return []byte(a.out), a.err
				}
			}
		}
		return next(args...)
	})
}

func captureWarnings(t *testing.T) *strings.Builder {
	t.Helper()
	var b strings.Builder
	orig := warnOutput
	warnOutput = &b
	t.Cleanup(func() { warnOutput = orig })
	return &b
}

const attestationsEndpoint = reposPrefix + repo + "/attestations/sha256:"

// TestVerifyReleaseAsset_PrivateRepository pins the one case in which a
// download without a verified attestation is let through: GitHub reports the
// repository private AND no attestation for these bytes. Every other outcome
// stays a rejection.
func TestVerifyReleaseAsset_PrivateRepository(t *testing.T) {
	private := ghAnswer{out: "true\n"}
	tests := []struct {
		name      string
		attested  []subject
		answers   map[string]ghAnswer
		wantSkip  bool
		wantInErr []string
	}{
		{name: "private repository without attestations is let through with a warning",
			answers: map[string]ghAnswer{reposPrefix + repo: private}, wantSkip: true},
		{name: "empty attestation list counts as none",
			answers:  map[string]ghAnswer{reposPrefix + repo: private, attestationsEndpoint: {out: "0\n"}},
			wantSkip: true},
		{name: "public repository without attestations is refused",
			wantInErr: []string{"HTTP 404"}},
		{name: "private repository with a non-matching attestation is refused",
			attested:  []subject{{"gol", olderContent}},
			answers:   map[string]ghAnswer{reposPrefix + repo: private, attestationsEndpoint: {out: "2\n"}},
			wantInErr: []string{"HTTP 404"}},
		{name: "attestation lookup auth failure is refused",
			answers:   map[string]ghAnswer{reposPrefix + repo: private, attestationsEndpoint: {err: errors.New("gh: Bad credentials (HTTP 401)")}},
			wantInErr: []string{"HTTP 404"}},
		{name: "attestation lookup rate limit is refused",
			answers:   map[string]ghAnswer{reposPrefix + repo: private, attestationsEndpoint: {err: errors.New("gh: API rate limit exceeded (HTTP 403)")}},
			wantInErr: []string{"HTTP 404"}},
		{name: "unparseable attestation count is refused",
			answers:   map[string]ghAnswer{reposPrefix + repo: private, attestationsEndpoint: {out: "{}"}},
			wantInErr: []string{"HTTP 404"}},
		{name: "visibility lookup network failure is refused",
			answers:   map[string]ghAnswer{reposPrefix + repo: {err: errors.New("dial tcp: lookup api.github.com: no such host")}},
			wantInErr: []string{"HTTP 404"}},
		{name: "unparseable visibility is refused",
			answers:   map[string]ghAnswer{reposPrefix + repo: {out: "null\n"}},
			wantInErr: []string{"HTTP 404"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeGhAttestation(t, releaseCert, tt.attested...)
			overrideGhAPI(t, tt.answers)
			warnings := captureWarnings(t)

			err := verifyReleaseAsset(releaseTag, writeFile(t, publishedContent))
			if !tt.wantSkip {
				assertVerificationError(t, err, tt.wantInErr)
				if warnings.Len() != 0 {
					t.Errorf("unexpected warning on a rejection: %q", warnings.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(warnings.String(), "provenance NOT verified for golem "+releaseTag) {
				t.Errorf("warning = %q, want the skipped-verification warning", warnings.String())
			}
		})
	}
}

// TestVerifyReleaseAsset_PrivateRepositoryUnreadableFile refuses when the
// download cannot be hashed for the absence check.
func TestVerifyReleaseAsset_PrivateRepositoryUnreadableFile(t *testing.T) {
	runGhStub(t, func(args ...string) ([]byte, error) {
		if args[0] == "--version" {
			return []byte("gh version 2.98.0\n"), nil
		}
		if args[0] == "api" {
			return []byte("true\n"), nil
		}
		return nil, errors.New("Error: HTTP 404: Not Found")
	})
	err := verifyReleaseAsset(releaseTag, filepath.Join(t.TempDir(), "gol"))
	assertVerificationError(t, err, []string{"an unreadable file"})
}

// TestDownloadRelease_PrivateRepositoryStillChecksVersion drives both install
// paths for an unattested release of a private repository: the binary is
// installed only when its reported version matches.
func TestDownloadRelease_PrivateRepositoryStillChecksVersion(t *testing.T) {
	for _, reports := range []string{releaseTag, olderTag} {
		wantErr := reports != releaseTag
		content := tamperedContent
		serve := func(t *testing.T) {
			fakeGhAttestation(t, releaseCert)
			overrideGhAPI(t, map[string]ghAnswer{reposPrefix + repo: {out: "true\n"}})
			runStagedVersionStub(t, func(string) ([]byte, error) { return []byte(reports + "\n"), nil })
			captureWarnings(t)
		}
		t.Run("in place/reports "+reports, func(t *testing.T) {
			execPath := fakeInstall(t, t.TempDir())
			stagedDownload(t, content)
			serve(t)
			stubChmodFile(t, func(string, os.FileMode) error { return nil })

			err := downloadRelease(releaseTag)

			assertInstallOutcome(t, err, wantErr, execPath, content)
		})
		t.Run("sudo/reports "+reports, func(t *testing.T) {
			if runtime.GOOS == osWindows {
				t.Skip("sudo path is not used on Windows")
			}
			stubMkdirTemp(t, t.TempDir())
			targetDir := t.TempDir()
			dst := filepath.Join(targetDir, "gol")
			if err := os.WriteFile(dst, []byte("original binary"), 0o755); err != nil {
				t.Fatal(err)
			}
			rec := fakeSudoInstall(t, content)
			serve(t)

			err := downloadReleaseWithSudo(releaseTag, dst, targetDir, "gol")

			assertInstallOutcome(t, err, wantErr, dst, content)
			rejectedBy := ""
			if wantErr {
				rejectedBy = "version"
			}
			assertSudoSequence(t, rec.seq, rejectedBy)
		})
	}
}
