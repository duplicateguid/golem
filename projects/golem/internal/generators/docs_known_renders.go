package generators

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// priorDocsRenders records the sha256 of every prior golem render of each
// managed docs layout/archetype, keyed by the file's path relative to docs/.
// The docs templates are written verbatim, so a template's hash is its render's
// hash. The current template is recognised by comparing against it directly
// and is never listed here.
//
// When a managed docs template changes, append the hash of its previous
// content (`git show HEAD:<template> | sha256sum`) to that path's entry so
// repos still carrying the old, unedited render keep receiving upgrades
// instead of being treated as customised.
var priorDocsRenders = map[string][]string{
	"layouts/index.html": {
		"77bd1eb5f214b43b134e86b52cd50a79359889f981d36f78a740fe25fa0e004f",
	},
	"layouts/partials/docs/sidebar.html": {
		"ab4b26e5094d4db29aeb63a99acb68626b49cdd81924085c8204cd8707f9225d",
	},
	"layouts/_default/baseof.html": {
		"aafa2cd34c0a856f25dd79bba652c8a10676f3bd7391ced052c658e5349e16ee",
	},
	"layouts/docs/baseof.html": {
		"1bb8d337a73cb62d05bf0a1b52cb15bf57427a7dfab4f9727cc125d030f4738b",
		"aee971e36ae948e3933193115715d5adf24bb8449f379e7c03c699edabce7bf9",
	},
	"layouts/docs/list.html": {
		"f2042a5f6d6bc263aee763a2ec8bd6a65b401c705d7ac229fab95d833bedce2a",
		"a5daabb14c0760b5c274806516791833e1f9a2b612d731e675692880e1a9d5ca",
	},
	"layouts/partials/head.html": {
		"3bb460e4ba10608d241609cb4edfd681d73cd398fac1fae47c48b535bc95ce28",
	},
	"layouts/partials/header.html": {
		"d3b54c97ca6167f8dc724c5423a1c9eb4cf8df66156c2ddce3e8b2c45a26c31f",
	},
	"layouts/partials/docs/head.html": {
		"72238083f6dc8fcc8bee20c154b82ed00b0755ec5e92f5b77cdb27a68b4698f0",
	},
	"layouts/partials/docs/top-header.html": {
		"f6a9d6ce1dc2d97585591369e99e67bde48e2a41d396955b5bbe04c8327038ef",
	},
	"archetypes/adr.md": {
		"14496cc2f7a03e6f16e3b0cf0e93a9889b7b922120768fecd70a90b2fce8b53d",
	},
}

// docsDirName is the repo-relative directory the docs site lives in.
const docsDirName = "docs"

// managedDocsTemplates maps each managed docs file (relative to docs/) to its
// current template content.
func managedDocsTemplates() map[string]string {
	out := map[string]string{}
	for path, content := range (&DocsGenerator{}).managedFiles("") {
		out[filepath.ToSlash(path)] = content
	}
	return out
}

// isCustomisedDocsFile reports whether the managed docs file at the
// repo-relative path exists and carries content golem never rendered — the
// repo has customised it, so it is user-owned exactly like a `golem:keep`
// file. An unedited current or prior render is not customised (it is upgraded
// in place), nor is a missing file or a path golem does not manage.
func isCustomisedDocsFile(root, relPath string) bool {
	rel, inDocs := strings.CutPrefix(filepath.ToSlash(relPath), docsDirName+"/")
	if !inDocs {
		return false
	}
	current, managed := managedDocsTemplates()[rel]
	if !managed {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		return false
	}
	// A Windows checkout carries CRLF endings; that is not a customisation.
	actual := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	if string(actual) == current {
		return false
	}
	return !isPriorDocsRender(filepath.ToSlash(rel), actual)
}

// isPriorDocsRender reports whether content is byte-identical to a prior golem
// render of the managed docs file at rel (relative to docs/).
func isPriorDocsRender(rel string, content []byte) bool {
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	for _, known := range priorDocsRenders[rel] {
		if known == digest {
			return true
		}
	}
	return false
}
