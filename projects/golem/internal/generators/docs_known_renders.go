package generators

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// priorDocsRenders records the sha256 of every render of the layouts, archetypes
// and stylesheet golem wrote for its earlier docs theme, keyed by the file's path
// relative to docs/. The templates were written verbatim, so a template's hash is
// its render's hash.
//
// golem no longer writes or owns any of these files. The hashes are how it
// recognises its own unedited ones in an existing site.
var priorDocsRenders = map[string][]string{
	"layouts/index.html": {
		"77bd1eb5f214b43b134e86b52cd50a79359889f981d36f78a740fe25fa0e004f",
		"92e6dee0b84b45eb1b13262e9cf6ae8ee1d952503a8494b309fd0ee3fcb153c8",
	},
	"layouts/partials/docs/sidebar.html": {
		"ab4b26e5094d4db29aeb63a99acb68626b49cdd81924085c8204cd8707f9225d",
		"ad9f3561222bf3f25e6889a3a56b6f133828477d84794573f4ea5b2d318f7736",
	},
	"layouts/_default/baseof.html": {
		"aafa2cd34c0a856f25dd79bba652c8a10676f3bd7391ced052c658e5349e16ee",
		"ada07a1d52a79216bfdf1227e5336da9cc4c12fb8066ebaba54d2560363203ff",
	},
	"layouts/docs/baseof.html": {
		"1bb8d337a73cb62d05bf0a1b52cb15bf57427a7dfab4f9727cc125d030f4738b",
		"aee971e36ae948e3933193115715d5adf24bb8449f379e7c03c699edabce7bf9",
		"596c74a5dca802b087791419c6d9a5e33bfb6b78f9ec7fb8ffd76921912e3efb",
	},
	"layouts/docs/list.html": {
		"f2042a5f6d6bc263aee763a2ec8bd6a65b401c705d7ac229fab95d833bedce2a",
		"a5daabb14c0760b5c274806516791833e1f9a2b612d731e675692880e1a9d5ca",
		"9da3bec3039308503b53a9502e962d8e72dfcf3cbf202bfc30e821e1e1d37232",
	},
	"layouts/partials/head.html": {
		"3bb460e4ba10608d241609cb4edfd681d73cd398fac1fae47c48b535bc95ce28",
		"c0cde75ad3dd1076d0319f32b3c8ea174266113d09a70c246c98254ec51540ed",
	},
	"layouts/partials/header.html": {
		"d3b54c97ca6167f8dc724c5423a1c9eb4cf8df66156c2ddce3e8b2c45a26c31f",
		"87dd87aa30575420e743316e81e5437e22434882dbe1b9e0d9ad249349ed2e0b",
	},
	"layouts/partials/docs/head.html": {
		"72238083f6dc8fcc8bee20c154b82ed00b0755ec5e92f5b77cdb27a68b4698f0",
		"bd27e72b2a2c0fc2f690d991e0888c16fbf87e9faaf19b9b8d338054caaf5b14",
	},
	"layouts/partials/docs/top-header.html": {
		"f6a9d6ce1dc2d97585591369e99e67bde48e2a41d396955b5bbe04c8327038ef",
		"a26b91c72a4c00c8e1679d3d47aaeb5fbc03108363a333a742ccb888445058ce",
	},
	"layouts/docs/adr-list.html": {
		"37ef14a9e86d9f254c13a3d2100f520fb5e336f75236634cac09fd01fb2ecbad",
	},
	"archetypes/adr.md": {
		"14496cc2f7a03e6f16e3b0cf0e93a9889b7b922120768fecd70a90b2fce8b53d",
		"48fc13210f7cc9e9dc92660cb3a0fe159d8624985885a3f46cd545cc3452516d",
	},
	"archetypes/default.md": {
		"dc5f251171c61693b2a42dc275244a161374538f83e5b20381eef8e6b74749a2",
	},
	"assets/css/custom.css": {
		"474c20e28ebc2f3c59bff1e7d720da0160ae44d26114baa9d87b160146193184",
	},
}

// docsDirName is the repo-relative directory the docs site lives in.
const docsDirName = "docs"

// unchangedGolemDocsFiles returns, sorted, the repo-relative paths of the files
// under root that are byte-identical to a render golem wrote of them.
func unchangedGolemDocsFiles(root string) []string {
	var found []string
	for _, rel := range slices.Sorted(maps.Keys(priorDocsRenders)) {
		repoRel := docsDirName + "/" + rel
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(repoRel)))
		if err != nil {
			continue
		}
		// A Windows checkout carries CRLF endings; that is not an edit.
		if isPriorDocsRender(rel, bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))) {
			found = append(found, repoRel)
		}
	}
	return found
}

// isPriorDocsRender reports whether content is byte-identical to a render golem
// wrote of the docs file at rel (relative to docs/).
func isPriorDocsRender(rel string, content []byte) bool {
	sum := sha256.Sum256(content)
	return slices.Contains(priorDocsRenders[rel], hex.EncodeToString(sum[:]))
}
