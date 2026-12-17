package main

// The layers of the index (spec §1.2, §4.3). A layer that is not ok is said
// in words: a warning is one, not a failure, and a status this build does not
// know is shown as its text.

const (
	layerOK      = "ok"
	layerWarning = "warning"

	layerNotice = " index: "
)

// notice is one thing to say about a layer of the index.
type notice struct {
	role Role
	text string
}

// layerNotices says what is wrong with each layer that is not ok. A layer
// that reports an error text while ok is said too, so that nothing is dropped.
func layerNotices(layers []Layer) []notice {
	var notices []notice
	for _, l := range layers {
		if l.Status == layerOK && l.Error == "" {
			continue
		}
		role := Danger
		if l.Status == layerWarning || l.Status == layerOK {
			role = Warning
		}
		text := oneLine(l.Layer) + layerNotice + oneLine(l.Status)
		if l.Error != "" {
			text += ": " + oneLine(l.Error)
		}
		notices = append(notices, notice{role, text})
	}
	return notices
}
