package preflight

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// cache.go owns the preflight success cache: the record, written after a
// successful check, that lets the next invocation skip the work.
//
// ── What the stamp has to say, and why ─────────────────────────
//
// The stamp used to be a bare RFC3339 timestamp, and [IsFresh] a bare mtime/TTL
// comparison. That made a cache hit mean only "some preflight passed here
// recently" — never "the preflight THIS command needs passed". Two individually
// correct designs then composed into a hole: scoping gives a metadata-only
// command to no operations at all (correct: it genuinely needs no tools) and
// the cache keeps a success for 24h (correct: the hot path must stay free), so
// `gol plugin list` — which verifies ZERO tools — wrote the same global
// stamp as a run that had verified the entire mandatory tier, and every command
// for the next 24 hours took the hit and skipped the gate outright.
//
// The fix is in the data model, not in a comparison: the stamp now records what
// the run it represents actually covered, and a hit is honoured only when that
// recording covers what the current command needs. Concretely a stamp carries
//
//   - the operation set that was verified, so scope is a SUBSET test rather
//     than a presence test — a narrower run can no longer vouch for a wider
//     one, and a zero-operation run vouches for nothing at all;
//   - the policy the run was checked under, so a permissive local pass (which
//     tolerates version mismatches) cannot satisfy the strict CI gate;
//   - the CLI build and the digest of the required-tool range table
//     ([toolreq.Digest]), so a stamp cannot outlive the checks or the ranges
//     that produced it;
//   - the version of the semver plugin that was verified, so swapping the
//     plugin re-checks the commands that resolve a version;
//   - the format version, so a stamp this build cannot interpret is re-earned
//     rather than guessed at.
//
// Every field the stamp records is compared. A field that is written and never
// read is indistinguishable from one that is enforced, right up until it
// matters.

// stampFileName is the name of the success stamp inside the config dir.
const stampFileName = "preflight-ok"

// stampFormat is the version of the stamp document. It MUST be incremented
// whenever the meaning of an existing field changes or a newly required field
// is added, because a stamp is a claim about a completed verification and
// reading an older one under new rules would honour a claim that was never
// made. A mismatch is not an error: it is simply a cache miss.
//
// Format 3 replaced the embedded-manifest digest with the digest of
// core's required-tool range table. Format 4 added the semver plugin's version.
const stampFormat = 4

// DefaultTTL is how long a success stamp is honored when no TTL is
// configured. The real value is sourced from config by the config task;
// this is the built-in default.
const DefaultTTL = 24 * time.Hour

// ── filesystem / time seams for testing ──────────────────────────────────

// timeNowFn is a seam for testing time-dependent logic (mirrors the
// internal/toolinventory pattern).
var timeNowFn = time.Now

// statFn stats a path, for the report's PATH scan.
var statFn = os.Stat

// mkdirFn creates the config dir when writing the stamp, with the permissions
// the config package gives it.
var mkdirFn = config.MakeDir

// writeFileFn writes the stamp file.
var writeFileFn = os.WriteFile

// readStampFn reads the stamp file. It is the ONE filesystem call the cache-hit
// path is allowed (see perf_test.go), replacing the previous stat: the stamp's
// content is now what decides freshness, so its mtime is never consulted and a
// stat would be a second syscall answering a worse question.
var readStampFn = os.ReadFile

// requirementsDigestFn resolves the digest of the required-tool range table in
// force. It is a seam so the ranges-changed path is testable without editing
// the compiled-in table.
var requirementsDigestFn = toolreq.Digest

// Scope describes the preflight a single [Run] performs: which operations its
// check covers, under which policy, for which CLI build. It is both the thing
// recorded in a stamp and the thing a stamp is tested against, so the two can
// never be described by different structures and drift apart.
type Scope struct {
	// Operations are the units of work the running command performs, and
	// therefore the tools its check verifies. An empty slice is
	// meaningful and is the crux of stamp scoping: it says the run verified no tools,
	// so its stamp can satisfy only another zero-operation command.
	Operations []toolreq.Operation

	// Strict reports whether the run was checked under the CI policy, which
	// fails on a version mismatch, rather than the local policy, which warns
	// and continues. A permissive pass is not a strict pass, so a stamp
	// written with Strict=false cannot satisfy a Strict=true run.
	Strict bool

	// CLIVersion identifies the golem build that performed the check. A
	// different build ships different checks and different ranges, so its
	// verdict is not transferable.
	CLIVersion string

	// SemverVersion is the manifest version of the installed semver plugin, or
	// "" when there is no usable one. It is compared only when Operations
	// includes [toolreq.OpVersion].
	SemverVersion string
}

// stampDoc is the on-disk form of a recorded preflight success. Field names are
// part of the file format; changing one requires bumping [stampFormat].
type stampDoc struct {
	Format             int       `json:"format"`
	StampedAt          time.Time `json:"stampedAt"`
	CLIVersion         string    `json:"cliVersion"`
	RequirementsDigest string    `json:"requirementsDigest"`
	Strict             bool      `json:"strict"`
	// Operations are stored as their stable spellings rather than as enum
	// ordinals so the file stays readable and a reordering of the enum cannot
	// silently re-map a recorded scope onto different tools.
	Operations    []string `json:"operations"`
	SemverVersion string   `json:"semverVersion"`
}

// StampPath returns the full path to the success stamp for a config dir.
func StampPath(configDir string) string {
	return filepath.Join(configDir, stampFileName)
}

// IsFresh reports whether configDir holds an unexpired success stamp that
// covers want: same format, same CLI build, same required-tool ranges, a policy
// at least as strict, and an operation set that INCLUDES every operation want
// requires.
//
// It performs exactly one filesystem call — reading the stamp — and no
// exec.LookPath, no subprocess and no network call, so the satisfied-preflight
// path stays near zero cost on every run. A missing, unreadable,
// unparseable, expired or insufficiently-scoped stamp all return false so the
// preflight re-runs: the cache never fails towards trusting itself.
func IsFresh(configDir string, ttl time.Duration, want Scope) bool {
	data, err := readStampFn(StampPath(configDir))
	if err != nil {
		return false
	}
	var doc stampDoc
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	return doc.satisfies(want, ttl, timeNowFn())
}

// satisfies reports whether the recorded run is a valid substitute for a run of
// want at time now.
func (d stampDoc) satisfies(want Scope, ttl time.Duration, now time.Time) bool {
	if d.Format != stampFormat {
		return false
	}
	// A stamp dated in the future is as untrustworthy as an expired one: it
	// implies a clock change between the two runs, which is exactly when a
	// duration comparison stops meaning what it says.
	if elapsed := now.Sub(d.StampedAt); elapsed < 0 || elapsed >= ttl {
		return false
	}
	if d.CLIVersion != want.CLIVersion || d.RequirementsDigest != requirementsDigestFn() {
		return false
	}
	if want.Strict && !d.Strict {
		return false
	}
	if slices.Contains(want.Operations, toolreq.OpVersion) && d.SemverVersion != want.SemverVersion {
		return false
	}
	return d.covers(want.Operations)
}

// covers reports whether every requested operation was verified by the recorded
// run. A recorded name this build no longer knows matches nothing, so a retired
// operation can never stand in for a live one.
func (d stampDoc) covers(want []toolreq.Operation) bool {
	verified := make(map[string]bool, len(d.Operations))
	for _, name := range d.Operations {
		verified[name] = true
	}
	for _, op := range want {
		if !verified[op.String()] {
			return false
		}
	}
	return true
}

// WriteStamp records a successful preflight of scope by writing the stamp file,
// creating configDir if needed. Callers must invoke it only after a successful
// check, so a failed run leaves no stamp and the next invocation re-checks.
//
// The stamp always describes the run that produced it. It is never merged with
// an existing stamp: a union of two scopes verified at different times would
// claim a single verification that never happened, and its timestamp could then
// only be wrong about one half of it.
func WriteStamp(configDir string, scope Scope) error {
	if err := mkdirFn(configDir); err != nil {
		return fmt.Errorf("create config dir %q: %w", configDir, err)
	}

	doc := stampDoc{
		Format:             stampFormat,
		StampedAt:          timeNowFn().UTC(),
		CLIVersion:         scope.CLIVersion,
		RequirementsDigest: requirementsDigestFn(),
		Strict:             scope.Strict,
		Operations:         operationNames(scope.Operations),
		SemverVersion:      scope.SemverVersion,
	}
	content, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode preflight stamp: %w", err)
	}

	path := StampPath(configDir)
	if err := writeFileFn(path, append(content, '\n'), 0o644); err != nil {
		return fmt.Errorf("write preflight stamp %q: %w", path, err)
	}
	return nil
}

// operationNames renders operations as their stable spellings. It always
// returns a non-nil slice so an empty scope is recorded as `[]` — an explicit
// "this run verified no tools" — rather than as JSON null.
func operationNames(ops []toolreq.Operation) []string {
	names := make([]string, 0, len(ops))
	for _, op := range ops {
		names = append(names, op.String())
	}
	return names
}
