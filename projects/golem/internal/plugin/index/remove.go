package index

import (
	"errors"
	"io/fs"
	"os"
)

// Remove deletes repo's entry. No entry is not an error.
func (c *Cache) Remove(repo string) error {
	path, err := c.cacheFile(repo)
	if err != nil {
		return err
	}
	unlock, err := c.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Offering returns every entry that offers name, the one [Index.Resolve] would
// choose first.
func (ix *Index) Offering(name string, offers OffersFunc) []RepoEntry {
	return ix.matches(name, offers)
}

// CleanLine is the first line of remote or error text without control
// characters, for printing.
func CleanLine(s string) string { return stripControl(oneLine(s)) }
