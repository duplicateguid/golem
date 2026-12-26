package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"

	"udit.ca/golem/internal/layout"
)

// DefaultScanExcludes returns the scan.exclude list a config starts with: git's
// data and the directories under artifacts/ that hold reports about the code,
// never the code itself.
func DefaultScanExcludes() []string {
	return []string{".git", "artifacts/sboms", "artifacts/sarif", "artifacts/logs"}
}

// ScanExclude is one path that the user config keeps out of security scans.
type ScanExclude struct {
	// Path is slash-separated and relative to the root of whichever repository
	// is scanned.
	Path string
	// Seeded is true for the paths of DefaultScanExcludes.
	Seeded bool
}

// ScanExcludes returns the scan.exclude entries of the user config, under the
// rules of the list of the same name in a repository's layout file. An entry
// that breaks them is reported and left out, so one mistake never fails a scan
// or drops the rest of the list. A value that is not a list is reported and
// replaced by DefaultScanExcludes. An empty list is a choice and is kept. Both
// reports are errors because `gol build` logs nothing below that level.
func ScanExcludes() []ScanExclude {
	seed := DefaultScanExcludes()
	var excludes []ScanExclude
	for _, raw := range scanExcludeEntries() {
		entry, err := normalizeScanExclude(raw)
		if err != nil {
			log.Error("ignoring an invalid entry in the user config", "key", layout.ScanExcludeKey,
				"entry", raw, "file", ConfigFilePath(), "err", err)
			continue
		}
		excludes = append(excludes, ScanExclude{Path: entry, Seeded: slices.Contains(seed, entry)})
	}
	return excludes
}

// normalizeScanExclude refuses what YAML did not read as text: the number 010,
// for one, no longer says which name was written.
func normalizeScanExclude(raw any) (string, error) {
	entry, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%v is not text; put the path in quotes", raw)
	}
	return layout.NormalizeScanExclude(entry)
}

// scanExcludeEntries returns the configured list as it was written, or the seed
// when there is none.
func scanExcludeEntries() []any {
	section, key, _ := strings.Cut(layout.ScanExcludeKey, ".")
	value := viper.Get(layout.ScanExcludeKey)
	// viper reads a key without a value as an absent one.
	if settings, ok := viper.Get(section).(map[string]any); ok {
		if written, present := settings[key]; present && written == nil {
			value = nil
		}
	}
	switch list := value.(type) {
	case []any:
		return list
	case []string:
		return anySlice(list)
	}
	if viper.IsSet(section) {
		log.Error("the value in the user config is not a list; using the default paths",
			"key", layout.ScanExcludeKey, "file", ConfigFilePath())
	}
	return anySlice(DefaultScanExcludes())
}

func anySlice(list []string) []any {
	entries := make([]any, len(list))
	for i, entry := range list {
		entries[i] = entry
	}
	return entries
}
