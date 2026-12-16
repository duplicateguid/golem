package eject

import (
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// This file keeps `golem:generated` ownership markers out of the user-owned
// override taskfile.
//
// A `golem:generated` marker means "golem manages this; your edits will be
// overwritten". The managed override sibling — golem-tasks.yaml — is the one
// artifact whose entire purpose is to be user-owned, so a marker inside it is a
// false ownership signal: a user who ejected a task precisely in order to
// customize it opens the sibling, reads "generated", and concludes the opposite
// of what eject just promised them.
//
// Only the migrate path could ever carry one. Ejecting a task the root taskfile
// already manages moves the YAML node verbatim so comments and task-local vars
// ride along, and the section markers are comments attached to that node's
// subtree. The seed and --force re-seed paths build the body from the rendered
// seed, which is a bare task body with no markers — which is why the seeded
// eject already produced a marker-free sibling.
//
// Stripping is deliberately narrow. It removes marker LINES only, leaving every
// other comment line, and every value, exactly as it was: an ejected task body
// is byte-identical to the migrated node apart from the removed markers. In
// particular the descriptive "Managed by golem — safe to customize if needed."
// banner that golem renders on the line after a begin marker is ordinary
// documentation and survives.
//
// The root taskfile is untouched by this: only the nodes that leave it are
// stripped, so the managed sections that stay behind keep correct markers and
// remain drift-detectable.

// markerKeyword is the substring common to both marker keywords, used as a cheap
// pre-filter so untouched comments skip the per-line scan entirely.
const markerKeyword = "golem:generated"

// siblingMarkerStyle is the comment style section markers take in the managed
// override taskfile. The sibling is always YAML, so the style is fixed.
var siblingMarkerStyle = generators.MarkerStyleForFilename(DefaultSiblingFile)

// stripGeneratedMarkers removes every `golem:generated` / `golem:generated-end`
// marker line from the comments attached to the given nodes and their entire
// subtrees. Non-marker comment lines, and all values, are left untouched. Nil
// nodes are ignored.
func stripGeneratedMarkers(nodes ...*yaml.Node) {
	for _, node := range nodes {
		stripNodeMarkers(node)
	}
}

// stripNodeMarkers strips marker lines from one node's three comment slots and
// recurses into its children.
func stripNodeMarkers(node *yaml.Node) {
	if node == nil {
		return
	}
	node.HeadComment = dropMarkerLines(node.HeadComment)
	node.LineComment = dropMarkerLines(node.LineComment)
	node.FootComment = dropMarkerLines(node.FootComment)
	for _, child := range node.Content {
		stripNodeMarkers(child)
	}
}

// dropMarkerLines returns comment with every managed-section marker line
// removed, preserving the order and spacing of the lines that remain. A comment
// consisting only of markers becomes empty, which the encoder omits entirely.
func dropMarkerLines(comment string) string {
	if comment == "" || !strings.Contains(comment, markerKeyword) {
		return comment
	}
	lines := strings.Split(comment, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if generators.IsSectionMarkerLine(line, siblingMarkerStyle) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// stripEjectedTaskMarkers removes ownership markers from the entry named name in
// the override taskfile's tasks mapping: the key node and its whole value
// subtree. It is called at every seam that writes a task into the sibling, so
// "the sibling carries no markers" holds by construction on the migrate, seed
// and --force re-seed paths alike rather than by coincidence of how each path
// happens to build its body.
func stripEjectedTaskMarkers(sibTasks *yaml.Node, name string) {
	keyNode, valNode := mappingEntry(sibTasks, name)
	stripGeneratedMarkers(keyNode, valNode)
}
