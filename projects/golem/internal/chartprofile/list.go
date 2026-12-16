package chartprofile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Profile summarises one profile directory for a cluster: its name and the
// charts it carries an override file for.
type Profile struct {
	Name string
	// Charts are the chart names owning a <chart>-overrides.yaml in the
	// profile directory, sorted. Entries that are not override files are not
	// charts and are left out.
	Charts []string
}

// IsDefault reports whether p is the layer applied to every deploy.
func (p Profile) IsDefault() bool {
	return p.Name == DefaultProfile
}

// List enumerates every profile defined for cluster, in the order
// [AvailableProfiles] returns them (DefaultProfile first, the rest sorted),
// with the charts each one touches. It is the resolver run across the
// cluster's whole tree rather than one (cluster, profile, chart) triple.
//
// A cluster with no profile tree yields no profiles rather than an error, as
// AvailableProfiles does. List only reads.
func List(repoRoot, cluster string) ([]Profile, error) {
	names, err := AvailableProfiles(repoRoot, cluster)
	if err != nil {
		return nil, err
	}

	profiles := make([]Profile, 0, len(names))
	for _, name := range names {
		charts, err := profileCharts(repoRoot, Dir(cluster, name))
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, Profile{Name: name, Charts: charts})
	}
	return profiles, nil
}

// profileCharts returns the sorted chart names owning a regular override file
// in dir.
func profileCharts(repoRoot, dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(repoRoot, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading profile directory %s: %w", dir, err)
	}

	var charts []string
	for _, entry := range entries {
		chart, ok := strings.CutSuffix(entry.Name(), fileSuffix)
		if !ok || chart == "" || !entry.Type().IsRegular() {
			continue
		}
		charts = append(charts, chart)
	}
	sort.Strings(charts)
	return charts, nil
}
