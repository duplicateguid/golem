package globalcfg

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// pathErrFormat prefixes an error with the file it concerns.
const pathErrFormat = "%s: %w"

// configHeader heads a global config created by [Apply].
const configHeader = "yaml-language-server: $schema=https://raw.githubusercontent.com/aquaproj/aqua/main/json-schema/aqua-yaml.json\n" +
	"\n" +
	"aqua global config, created by `gol tools`. Edit freely: Golem only adds\n" +
	"missing tools and raises pins below its minimums."

// Options tune [Apply].
type Options struct {
	// DryRun computes the report without writing anything.
	DryRun bool
	// RegistryData overrides the embedded registry; nil uses
	// manifest.Files()[manifest.RegistryFile].
	RegistryData []byte
}

// Report is the outcome of [Apply].
type Report struct {
	// Paths are the files considered.
	Paths Paths
	// DryRun reports that nothing was written.
	DryRun bool
	// Packages holds one change per tool, in input order.
	Packages []Change
	// Registries holds the global config's registry changes.
	Registries []Change
	// Policy holds the policy file's registry and allow-entry changes.
	Policy []Change
	// Config, PolicyFile and RegistryFile describe the writes.
	Config, PolicyFile, RegistryFile FileResult
}

// Plan is [Apply] in dry-run mode: the report of what would change.
func Plan(paths Paths, tools []Tool, probes map[string]Probe, std StandardRegistry) (Report, error) {
	return Apply(paths, tools, probes, std, Options{DryRun: true})
}

// Apply loads the global config (an empty one when missing) and the policy,
// merges the tools and registries, and writes the registry file, the policy and
// the global config in that order. Every merge runs before the first write, so
// a conflict leaves all files untouched. A document the merge did not change
// is not re-rendered, so the user's formatting survives a no-op run.
func Apply(paths Paths, tools []Tool, probes map[string]Probe, std StandardRegistry, opts Options) (Report, error) {
	r := Report{Paths: paths, DryRun: opts.DryRun}
	cfg, cfgExisted, err := loadDocument(paths.GlobalConfig)
	if err != nil {
		return r, err
	}
	if !cfgExisted {
		cfg = newDocument(configHeader)
	}
	res, err := MergeConfig(cfg, tools, probes, std, paths)
	if err != nil {
		return r, fmt.Errorf(pathErrFormat, paths.GlobalConfig, err)
	}
	r.Packages, r.Registries = res.Packages, res.Registries
	pol, polExisted, err := loadDocument(paths.Policy)
	if err != nil {
		return r, err
	}
	if pol, r.Policy, err = MergePolicy(pol, cfg, paths, standardNames(tools)); err != nil {
		return r, fmt.Errorf(pathErrFormat, paths.Policy, err)
	}
	return r, writeAll(&r, opts, files{
		config: cfg, configKeep: cfgExisted && !res.Changed(),
		policy: pol, policyKeep: polExisted && !anyMutation(r.Policy),
	})
}

// standardNames lists the installable tools resolved by the standard registry.
func standardNames(tools []Tool) []string {
	var out []string
	for _, t := range tools {
		if t.Installable && (t.Registry == "" || t.Registry == RegistryStandard) {
			out = append(out, t.Name)
		}
	}
	return out
}

// files are the merged documents and whether each may be left as it is.
type files struct {
	config, policy         *Document
	configKeep, policyKeep bool
}

func writeAll(r *Report, opts Options, f files) error {
	sess := NewSession()
	data := opts.RegistryData
	if data == nil {
		data = manifest.Files()[manifest.RegistryFile]
	}
	var err error
	if r.RegistryFile, err = sess.WriteFile(r.Paths.Registry, data, opts.DryRun); err != nil {
		return err
	}
	if r.PolicyFile, err = writeDocument(sess, r.Paths.Policy, f.policy, f.policyKeep, opts.DryRun); err != nil {
		return err
	}
	r.Config, err = writeDocument(sess, r.Paths.GlobalConfig, f.config, f.configKeep, opts.DryRun)
	return err
}

func writeDocument(sess *Session, path string, doc *Document, keep, dryRun bool) (FileResult, error) {
	if keep {
		target, err := resolveTarget(path)
		return FileResult{Path: path, Target: target, Existed: true}, err
	}
	data, err := doc.Bytes()
	if err != nil {
		return FileResult{Path: path}, err
	}
	return sess.WriteFile(path, data, dryRun)
}

// loadDocument parses the file at path; a missing file yields (nil, false).
func loadDocument(path string) (*Document, bool, error) {
	data, _, existed, err := readExisting(path)
	if err != nil || !existed {
		return nil, false, err
	}
	doc, err := ParseDocument(data)
	if err != nil {
		return nil, true, fmt.Errorf(pathErrFormat, path, err)
	}
	return doc, true, nil
}
