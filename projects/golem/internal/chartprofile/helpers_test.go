package chartprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// snapshotTree renders a deterministic, content-addressed description of every
// entry beneath root: relative path, mode and, for regular files, a digest of
// the contents. Comparing two snapshots proves an operation wrote nothing —
// neither new files, nor changed contents, nor changed permissions.
func snapshotTree(t *testing.T, root string) string {
	t.Helper()

	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		_, _ = fmt.Fprintf(&b, "%s mode=%s", filepath.ToSlash(rel), info.Mode())
		if info.Mode().IsRegular() {
			data, readErr := os.ReadFile(path) //nolint:gosec // test-owned temp tree
			if readErr != nil {
				return readErr
			}
			sum := sha256.Sum256(data)
			_, _ = fmt.Fprintf(&b, " size=%d sha256=%s", info.Size(), hex.EncodeToString(sum[:]))
		}
		_, _ = fmt.Fprintln(&b)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return b.String()
}
