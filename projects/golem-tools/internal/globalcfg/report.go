package globalcfg

import "fmt"

// Action is what a merge did to one package, registry or policy entry.
type Action int

// The actions a merge reports.
const (
	// Untouched means the entry was left exactly as it was.
	Untouched Action = iota
	// Added means a new entry was appended.
	Added
	// Bumped means an existing entry's version or ref was raised in place.
	Bumped
	// Skipped means the entry was deliberately not considered, e.g. a
	// check-only tool or an unparseable version.
	Skipped
)

// String returns the action's lower-case name.
func (a Action) String() string {
	switch a {
	case Untouched:
		return "untouched"
	case Added:
		return "added"
	case Bumped:
		return "bumped"
	case Skipped:
		return "skipped"
	default:
		return fmt.Sprintf("action(%d)", int(a))
	}
}

// Mutates reports whether the action changed the document.
func (a Action) Mutates() bool {
	switch a {
	case Added, Bumped:
		return true
	case Untouched, Skipped:
		return false
	default:
		return false
	}
}

// Change records the decision taken for one entry.
type Change struct {
	// Name identifies the entry: an aqua package name ("cli/cli"), a registry
	// name ("standard", "golem") or a policy allow entry ("allow golem").
	Name string
	// Action is what the merge did.
	Action Action
	// From is the previous version or ref, "" when there was none.
	From string
	// To is the new version or ref, "" when nothing was written.
	To string
	// Reason is a human-readable explanation of the decision.
	Reason string
}

// String renders the change on one line for printing.
func (c Change) String() string {
	return fmt.Sprintf("%-9s %s: %s", c.Action, c.Name, c.Reason)
}

// anyMutation reports whether any of the changes edited a document.
func anyMutation(changes ...[]Change) bool {
	for _, list := range changes {
		for _, c := range list {
			if c.Action.Mutates() {
				return true
			}
		}
	}
	return false
}
