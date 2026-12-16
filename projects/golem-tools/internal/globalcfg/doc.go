// Package globalcfg merges the Golem toolchain manifest into the user's
// existing aqua global configuration instead of installing into a private
// root.
//
// The package is split into a pure core and a thin I/O layer:
//
//   - [ResolvePaths] decides where the global config, the policy and the
//     Golem-owned registry file live, from an injected environment.
//   - [MergeConfig] and [MergePolicy] edit parsed [Document]s in place (no I/O),
//     preserving comments, key order and unknown keys, and return a structured
//     list of [Change]s.
//   - [Apply] (and its dry-run twin [Plan]) loads the files, runs the merges and
//     writes only what changed: atomically, through symlinks, preserving the
//     file mode, and backing every pre-existing file up once per [Session].
//
// The merge follows rule 4 of the tools plugin design: a manifest tool is added
// only when it is missing from PATH or every copy on PATH is below its minimum;
// a config entry pinned below the minimum is bumped to the manifest pin; nothing
// at or above the minimum is touched, check-only tools are never added and
// nothing is ever lowered.
package globalcfg
