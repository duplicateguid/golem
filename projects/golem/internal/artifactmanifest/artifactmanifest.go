// Package artifactmanifest defines the record golem writes into an artifact
// directory of the entries the last build placed there. The builder writes it
// and the scan exclusions read it, so its format lives in neither.
package artifactmanifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// FileName is the name of the record inside an artifact directory.
const FileName = ".golem-artifacts.json"

// Version is the on-disk schema version.
const Version = 1

// ErrUnsupported is a record this golem cannot interpret.
var ErrUnsupported = errors.New("unsupported artifact manifest")

// Manifest is the on-disk record. Entries are names of direct children of the
// directory, which may be files or directories.
type Manifest struct {
	Version int      `json:"version"`
	Entries []string `json:"entries"`
}

// Read returns the record in dir. Unlike the builder, which owns nothing when a
// record is damaged, a caller of Read must be able to tell "nothing recorded"
// from "not known", so everything but a complete record is an error.
func Read(dir string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("decoding %s: %w", FileName, err)
	}
	if m.Version != Version || m.Entries == nil {
		return Manifest{}, fmt.Errorf("%w: version %d", ErrUnsupported, m.Version)
	}
	return m, nil
}
