package generators

// Package generators — seed_contract.go defines THE create-mode scaffold-seed
// contract: the second ownership model, which the drift engine could not
// represent.
//
// Golem has two kinds of user ownership, and until this file existed only one
// of them was expressible:
//
//	| Ownership                                   | Signal            | Modelled by  |
//	|---------------------------------------------|-------------------|--------------|
//	| user took ownership of a generated file     | `golem:keep`     | ExpectedFile.Owned |
//	| golem seeded the file once, never again    | WriteModeCreate   | this file    |
//
// `golem:keep` cannot stand in for the second: marking a scaffold seed `keep`
// would freeze it against the one-time seeding it exists for. So the create-mode
// contract is resolved here, from the write mode plus the bytes on disk.
//
// The contract has to satisfy two requirements that pull in opposite directions,
// and getting only one of them is how the bug and its obvious "fix" both arise:
//
//   - PRESERVE. A seed the user has written into must never be reverted to the
//     template. `update workspace --yes` did exactly that to 11 of 11
//     create-mode artifacts — chart overrides carrying replica counts, image
//     tags and resource limits, and the whole Hugo docs scaffold — silently and
//     with no backup.
//   - REPAIR. A seed that holds no content must still be restorable. Deciding
//     purely on EXISTENCE is what made this unfixable from the other side: a
//     file truncated to zero bytes exists, so both `generate all` and
//     `generate all --update` reported `⊘ Skipped … (preserved)` and left it at
//     0 bytes forever. An empty `docs/go.mod` breaks every Hugo module build,
//     and nothing in the CLI could repair it.
//
// The discriminator is content, and it needs no new on-disk state: a blank file
// cannot contain user content, so restoring it can destroy nothing; a file
// byte-equal to the template is untouched (or was authored and reverted, which
// is the same file and the same correct verdict — up to date); anything else is
// assumed AUTHORED and preserved.
//
// KNOWN LIMITATION, stated rather than hidden: an untouched seed whose template
// changed across CLI versions is indistinguishable by content from an authored
// one, so it is preserved and will not receive template updates. Telling those
// two apart requires seed-time provenance (a recorded hash of what was written),
// which is deliberately out of scope here. The bias is intentional and follows
// the severity rule that makes this a blocker in the first place: data loss
// outranks a stale seed.

import (
	"bytes"
	"os"
	"unicode"
)

// seedIsBlank reports whether an on-disk artifact holds no content at all —
// empty, or nothing but whitespace. It is the safety predicate of the seed
// contract: a blank file cannot hold user content, so golem may restore it
// without destroying anything.
func seedIsBlank(content []byte) bool {
	return len(bytes.TrimFunc(content, unicode.IsSpace)) == 0
}

// seedAuthored reports whether an on-disk artifact is a create-mode scaffold
// seed the user has written into, and therefore must be left exactly as it is.
//
// It is asked only of content that already differs from the template, so a seed
// still carrying the template bytes never reaches it. A blank seed is not
// authored — that is the repair path.
func seedAuthored(mode WriteMode, actual []byte) bool {
	return mode == WriteModeCreate && !seedIsBlank(actual)
}

// createSeedWriteSkipped reports whether the write half must leave a create-mode
// seed alone. It replaces the bare existence test that made a truncated seed
// unrepairable: the file is skipped only when it actually holds content.
//
// An unreadable file is NOT skipped. Writing it then surfaces the real error,
// rather than silently reporting the file as "preserved" — the failure mode this
// whole contract exists to eliminate.
func createSeedWriteSkipped(path string) bool {
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return !seedIsBlank(content)
}
