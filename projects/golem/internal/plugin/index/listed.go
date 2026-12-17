package index

import "slices"

// Listed returns the names a built-in layer lists for repos of track, sorted:
// the seed's, and those of the shipped manager file when it is built in.
func (ix *Index) Listed(track Track) []string {
	var names []string
	for _, e := range ix.entries {
		if e.Track != track {
			continue
		}
		for name := range ix.builtInProvides[repoKey(e.Repo)] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ListedBy is [Index.Listed] for shipped, the index of a plugin manager taken
// to be installed from a built-in repo. It reads no file, so a release can be
// checked against the index it is about to ship.
func ListedBy(shipped []byte, track Track) ([]string, error) {
	ix, seed := seeded()
	f, err := Parse(shipped, LayerManager)
	if err != nil {
		return nil, err
	}
	if err := checkRenames(seed, f); err != nil {
		return nil, err
	}
	ix.add(f, LayerManager, true)
	ix.addBuiltIn(f)
	return ix.Listed(track), nil
}
