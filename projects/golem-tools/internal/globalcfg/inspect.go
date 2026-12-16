package globalcfg

import "strings"

// Inspection is a read-only view of the files [Apply] writes.
type Inspection struct {
	// ConfigExists reports that the global config file exists.
	ConfigExists bool
	// ConfigErr is set when the global config cannot be read or parsed.
	ConfigErr error
	// Packages are the package names (no version) the global config lists.
	Packages map[string]bool
	// Versions are the pinned versions of those packages, keyed by name; ""
	// when the entry has none.
	Versions map[string]string
	// RegistryExists reports that the Golem registry file exists.
	RegistryExists bool
	// PolicyExists reports that the policy file exists.
	PolicyExists bool
}

// Inspect reads the global config, registry and policy at paths without
// writing anything.
func Inspect(paths Paths) Inspection {
	in := Inspection{Packages: map[string]bool{}, Versions: map[string]string{}}
	doc, existed, err := loadDocument(paths.GlobalConfig)
	in.ConfigExists, in.ConfigErr = existed, err
	if doc != nil {
		if pkgs, perr := lookupSeq(doc.top(), keyPackages); perr != nil {
			in.ConfigErr = perr
		} else {
			for _, n := range mappings(pkgs) {
				base, version, _ := strings.Cut(mapString(n, keyName), versionSep)
				if version == "" {
					version = mapString(n, keyVersion)
				}
				in.Packages[base] = true
				in.Versions[base] = version
			}
		}
	}
	in.RegistryExists = pathExists(paths.Registry)
	in.PolicyExists = pathExists(paths.Policy)
	return in
}
