package preflight

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// cache_test.go covers the success stamp's data model and the scope it
// now records.
//
// The property under test throughout: a stamp is a claim about a verification
// that happened, and it may be honoured only for a run whose requirements that
// verification actually covered. Every field the stamp records is therefore
// asserted to be CONSULTED — a recorded-but-unread field is indistinguishable
// from an enforced one until the day it matters.

// rangeTestPinDigest fixes the required-tool range table digest so a case can
// vary it independently of the compiled-in [toolreq] table.
func rangeTestPinDigest(t *testing.T, digest string) {
	t.Helper()
	swapVar(t, &requirementsDigestFn, func() string { return digest })
}

func TestStampPath(t *testing.T) {
	got := StampPath("/etc/golem")
	want := filepath.Join("/etc/golem", stampFileName)
	if got != want {
		t.Errorf("StampPath = %q, want %q", got, want)
	}
}

// TestIsFresh_HonoursOnlyACoveringStamp is the stamp-coverage table at the primitive
// level: which recorded runs may stand in for which requested ones.
func TestIsFresh_HonoursOnlyACoveringStamp(t *testing.T) {
	const digest = "sha256:aaaa"
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	build := []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion}
	scan := []toolreq.Operation{toolreq.OpBuild, toolreq.OpScan, toolreq.OpVersion}
	sbom := []toolreq.Operation{toolreq.OpSBOM, toolreq.OpVersion}

	tests := []struct {
		name string
		// wrote is the scope the stamp records.
		wrote Scope
		// writeDigest is the requirements digest in force when it was written.
		// Empty means the same digest the read uses.
		writeDigest string
		// age is how long before "now" the stamp was written.
		age time.Duration
		// want is the scope being asked about.
		want Scope
		ttl  time.Duration
		hit  bool
		why  string
	}{
		{
			name:  "identical scope hits",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			hit:   true,
			why:   "the cache must still serve the command that earned it",
		},
		{
			name:  "a zero-operation stamp vouches for nothing",
			wrote: Scope{Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: build, Strict: true, CLIVersion: "5.0.0"},
			why:   "a command that verified no tools must not satisfy one that needs five",
		},
		{
			name:  "a zero-operation stamp still serves a zero-operation command",
			wrote: Scope{Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Strict: true, CLIVersion: "5.0.0"},
			hit:   true,
			why:   "`plugin list` after `config remote list` is a legitimate hit: both verified the same nothing",
		},
		{
			name:  "narrower does not cover wider",
			wrote: Scope{Operations: build, Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			why:   "helm was never verified by the stamped run",
		},
		{
			name:  "wider covers narrower",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: build, Strict: true, CLIVersion: "5.0.0"},
			hit:   true,
			why:   "everything the narrower run needs was verified",
		},
		{
			name: "operation order is irrelevant",
			wrote: Scope{
				Operations: []toolreq.Operation{toolreq.OpVersion, toolreq.OpBuild},
				Strict:     true, CLIVersion: "5.0.0",
			},
			want: Scope{Operations: build, Strict: true, CLIVersion: "5.0.0"},
			hit:  true,
			why:  "a scope is a set; ordering it differently must not cost a re-verification",
		},
		{
			name:  "scopes sharing only OpVersion do not cover each other",
			wrote: Scope{Operations: build, Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: sbom, Strict: true, CLIVersion: "5.0.0"},
			why:   "the live CI instance: `build projects` then `build sbom --repo`, and syft is never checked",
		},
		{
			name:  "a permissive stamp does not satisfy a strict run",
			wrote: Scope{Operations: scan, CLIVersion: "5.0.0"},
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			why:   "local tolerates a version mismatch that CI must fail on",
		},
		{
			name:  "a strict stamp satisfies a permissive run",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: scan, CLIVersion: "5.0.0"},
			hit:   true,
			why:   "the strict policy is a superset of the permissive one",
		},
		{
			name:  "a different CLI build does not carry over",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.1.0"},
			why:   "a different build ships different checks; its verdict is not this build's",
		},
		{
			name:        "a different required-tool range table does not carry over",
			wrote:       Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			writeDigest: "sha256:bbbb",
			want:        Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			why:         "the ranges changed, so what the stamped run verified is no longer what is required",
		},
		{
			name:  "an expired stamp is not a hit",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			age:   25 * time.Hour,
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			why:   "the TTL must still expire an otherwise perfect match",
		},
		{
			name:  "exactly the TTL is stale",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			age:   24 * time.Hour,
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			why:   "the boundary is exclusive, as it was before the stamp format changed",
		},
		{
			name:  "a stamp dated in the future is not a hit",
			wrote: Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			age:   -time.Hour,
			want:  Scope{Operations: scan, Strict: true, CLIVersion: "5.0.0"},
			why:   "a backwards clock is exactly when a duration comparison stops meaning what it says",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDigest := tc.writeDigest
			if writeDigest == "" {
				writeDigest = digest
			}

			rangeTestPinDigest(t, writeDigest)
			swapVar(t, &timeNowFn, func() time.Time { return base.Add(-tc.age) })
			if err := WriteStamp(dir, tc.wrote); err != nil {
				t.Fatalf("WriteStamp: %v", err)
			}

			rangeTestPinDigest(t, digest)
			swapVar(t, &timeNowFn, func() time.Time { return base })
			ttl := tc.ttl
			if ttl == 0 {
				ttl = 24 * time.Hour
			}
			if got := IsFresh(dir, ttl, tc.want); got != tc.hit {
				t.Errorf("IsFresh = %v, want %v — %s", got, tc.hit, tc.why)
			}
		})
	}
}

// TestIsFresh_RejectsAStampItCannotTrust covers the stamps that exist on disk
// but say nothing usable. Each must miss rather than be interpreted
// optimistically.
func TestIsFresh_RejectsAStampItCannotTrust(t *testing.T) {
	want := Scope{Operations: []toolreq.Operation{toolreq.OpBuild}, CLIVersion: "5.0.0"}

	tests := []struct {
		name    string
		content string
		// readDigest is the requirements digest in force when the stamp is
		// read. Most handcrafted stamps carry no digest, so the read side
		// agrees ("") in order to isolate the field each case is about.
		readDigest string
		hit        bool
		why        string
	}{
		{
			name:    "a well-formed current stamp is a hit (positive control)",
			content: rangeTestStampJSON(stampFormat, `"requirementsDigest":"","operations":["build"]`),
			hit:     true,
			why:     "without a passing control every rejection below could be an accident of the fixture",
		},
		{
			name:    "not written at all",
			content: "",
			why:     "a missing stamp is the cold path",
		},
		{
			name:    "not JSON",
			content: "this is not a preflight stamp\n",
			why:     "an unreadable stamp is not evidence that anything passed",
		},
		{
			name:    "the bare timestamp from before the stamp format changed",
			content: "2026-01-02T03:04:05Z\n",
			why:     "the format that could not express scope must never be honoured again",
		},
		{
			name:    "a future format version",
			content: rangeTestStampJSON(9999, `"operations":["build"]`),
			why:     "a stamp written by rules this build does not know is a claim it cannot read",
		},
		{
			name:    "a format-2 stamp from the manifest-digest era",
			content: rangeTestStampJSON(2, `"manifestDigest":"sha256:aaaa","operations":["build"]`),
			why:     "a stamp earned against exact pins is not a claim about ranges",
		},
		{
			name:       "a current stamp whose requirements digest differs",
			content:    rangeTestStampJSON(stampFormat, `"requirementsDigest":"sha256:old","operations":["build"]`),
			readDigest: "sha256:new",
			why:        "the ranges changed since the stamped run",
		},
		{
			name:       "a current stamp that recorded the digest under the old field name",
			content:    rangeTestStampJSON(stampFormat, `"manifestDigest":"sha256:new","operations":["build"]`),
			readDigest: "sha256:new",
			why:        "only requirementsDigest is read; a renamed field must not be honoured by accident",
		},
		{
			name:    "an empty JSON object",
			content: `{}`,
			why:     "field defaults must not add up to a valid claim",
		},
		{
			name:    "operations recorded as null",
			content: rangeTestStampJSON(stampFormat, `"operations":null`),
			why:     "an absent operation list vouches for nothing, exactly like an empty one",
		},
		{
			name:    "an operation name this build does not know",
			content: rangeTestStampJSON(stampFormat, `"operations":["frobnicate"]`),
			why:     "a retired operation name cannot stand in for a live one",
		},
		{
			name:    "a stamp built by a different CLI",
			content: strings.Replace(rangeTestStampJSON(stampFormat, `"operations":["build"]`), "5.0.0", "4.9.9", 1),
			why:     "a foreign build's verdict is not this build's",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			rangeTestPinDigest(t, tc.readDigest)
			swapVar(t, &timeNowFn, func() time.Time { return time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC) })
			if tc.content != "" {
				if err := os.WriteFile(StampPath(dir), []byte(tc.content), 0o600); err != nil {
					t.Fatalf("seed stamp: %v", err)
				}
			}
			if got := IsFresh(dir, 24*time.Hour, want); got != tc.hit {
				t.Errorf("IsFresh = %v for %s, want %v — %s", got, tc.name, tc.hit, tc.why)
			}
		})
	}
}

// rangeTestStampJSON renders a handcrafted stamp of format whose remaining
// fields (after stampedAt and cliVersion) are fields.
func rangeTestStampJSON(format int, fields string) string {
	return fmt.Sprintf(`{"format":%d,"stampedAt":"2026-01-02T03:04:05Z","cliVersion":"5.0.0",%s}`, format, fields)
}

// TestWriteStamp_RecordsWhatTheRunCovered pins the on-disk format. The stamp is
// read by a future process, so its shape is a contract, not an implementation
// detail.
func TestWriteStamp_RecordsWhatTheRunCovered(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "nested", "config")
	fixed := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	swapVar(t, &timeNowFn, func() time.Time { return fixed })
	rangeTestPinDigest(t, "sha256:cafe")

	scope := Scope{
		Operations: []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion},
		Strict:     true,
		CLIVersion: "5.0.3-alpha.409.ha428ac53",
	}
	if err := WriteStamp(dir, scope); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}

	raw, err := os.ReadFile(StampPath(dir))
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	var doc stampDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("stamp is not valid JSON (%v); content:\n%s", err, raw)
	}

	if doc.Format != stampFormat {
		t.Errorf("format = %d, want %d", doc.Format, stampFormat)
	}
	if !doc.StampedAt.Equal(fixed) {
		t.Errorf("stampedAt = %v, want %v", doc.StampedAt, fixed)
	}
	if doc.CLIVersion != scope.CLIVersion {
		t.Errorf("cliVersion = %q, want %q", doc.CLIVersion, scope.CLIVersion)
	}
	if doc.RequirementsDigest != "sha256:cafe" {
		t.Errorf("requirementsDigest = %q, want %q", doc.RequirementsDigest, "sha256:cafe")
	}
	if !doc.Strict {
		t.Error("strict = false, want true: the policy the run was checked under is part of the claim")
	}
	if got := strings.Join(doc.Operations, ","); got != "build,version" {
		t.Errorf("operations = %q, want %q", got, "build,version")
	}
}

// A zero-operation run must record an explicit empty list, not JSON null: "this
// run verified nothing" is a statement the file has to be able to make.
func TestWriteStamp_ZeroOperationScopeRecordsAnEmptyList(t *testing.T) {
	dir := t.TempDir()
	if err := WriteStamp(dir, Scope{CLIVersion: "5.0.0"}); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}
	raw, err := os.ReadFile(StampPath(dir))
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	if !strings.Contains(string(raw), `"operations": []`) {
		t.Errorf("stamp does not record an explicit empty operation list; content:\n%s", raw)
	}
}

func TestWriteStamp_Errors(t *testing.T) {
	sentinel := errors.New("boom")
	tests := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"mkdir", func(t *testing.T) {
			swapVar(t, &mkdirAllFn, func(string, os.FileMode) error { return sentinel })
		}},
		{"write", func(t *testing.T) {
			swapVar(t, &writeFileFn, func(string, []byte, os.FileMode) error { return sentinel })
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			err := WriteStamp(t.TempDir(), Scope{})
			if err == nil {
				t.Fatal("expected error")
			}
			if !errors.Is(err, sentinel) {
				t.Errorf("error = %v, want wrapped sentinel", err)
			}
		})
	}
}

// The stamp must round-trip through the REAL requirements digest, not only
// through a pinned test value: a digest helper that returned "" or a fresh value
// per call would satisfy every case above and then either never expire a stamp
// or never honour one in production.
func TestStamp_RoundTripsWithTheRealRequirementsDigest(t *testing.T) {
	dir := t.TempDir()
	scope := Scope{Operations: []toolreq.Operation{toolreq.OpVersion}, CLIVersion: "5.0.0"}

	if err := WriteStamp(dir, scope); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}
	if !IsFresh(dir, 24*time.Hour, scope) {
		t.Fatal("a stamp written against the real requirements digest did not satisfy an identical scope")
	}

	raw, err := os.ReadFile(StampPath(dir))
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	// The field name is part of the file format (format 3).
	if !strings.Contains(string(raw), `"requirementsDigest": "`+toolreq.Digest()+`"`) {
		t.Errorf("stamp does not record requirementsDigest = %q; content:\n%s", toolreq.Digest(), raw)
	}
	var doc stampDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal stamp: %v", err)
	}
	if doc.Format != 3 {
		t.Errorf("format = %d, want 3: the requirements digest replaced the manifest digest with the requirements digest", doc.Format)
	}
	if doc.RequirementsDigest != toolreq.Digest() {
		t.Errorf("recorded digest = %q, want the range table's %q", doc.RequirementsDigest, toolreq.Digest())
	}
	if !strings.HasPrefix(doc.RequirementsDigest, "sha256:") || len(doc.RequirementsDigest) != len("sha256:")+64 {
		t.Errorf("recorded digest %q is not a sha256 hex digest", doc.RequirementsDigest)
	}
}
