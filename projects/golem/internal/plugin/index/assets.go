package index

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

const (
	assetPrefix  = "golem-plugin-"
	assetSuffix  = ".tar.gz"
	digestPrefix = "sha256:"
	httpsPrefix  = "https://"
)

var (
	platformPartRe = regexp.MustCompile(`^[a-z0-9_]+$`)
	sha256Re       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// releaseDescriptor downloads the descriptor asset of rel, nil when it has none.
func (f *fetcher) releaseDescriptor(rel ghRelease) (*descriptor.Repo, error) {
	if d, ok := f.descs[rel.Tag]; ok {
		return d, nil
	}
	var d *descriptor.Repo
	if a, ok := rel.asset(descriptor.FileName); ok {
		var err error
		if d, err = f.downloadDescriptor(rel.Tag, a.Size); err != nil {
			return nil, err
		}
	}
	f.descs[rel.Tag] = d
	return d, nil
}

func (f *fetcher) downloadDescriptor(tag string, size int64) (*descriptor.Repo, error) {
	if size > maxDescriptorBytes {
		return nil, descriptorError(tag, errTooLarge)
	}
	out, err := runGHFn(withOutputLimit(f.ctx, maxDescriptorBytes), "release", "download",
		"--repo", f.entry.Repo, "--pattern", descriptor.FileName, "--output", "-", "--", tag)
	if err = ignoreNotFound(err); err != nil {
		return nil, err
	}
	return parseDescriptor(out, tag)
}

// rootDescriptor reads the committed descriptor at the default branch.
func (f *fetcher) rootDescriptor() (*descriptor.Repo, error) {
	out, err := runGHFn(withOutputLimit(f.ctx, maxDescriptorBytes), "api",
		"repos/"+f.entry.Repo+"/contents/"+descriptor.FileName, "-H", "Accept: application/vnd.github.raw")
	if err = ignoreNotFound(err); err != nil {
		return nil, err
	}
	return parseDescriptor(out, "the default branch")
}

func parseDescriptor(out []byte, where string) (*descriptor.Repo, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if len(out) > maxDescriptorBytes {
		return nil, descriptorError(where, errTooLarge)
	}
	// Remote descriptors tolerate unknown keys, so a newer one does not break
	// this gol; apiVersion and kind are still checked (§3.9 point 3).
	d, err := descriptor.ParseRemote(out)
	if err != nil {
		return nil, descriptorError(where, err)
	}
	return d, nil
}

func descriptorError(where string, err error) error {
	return fmt.Errorf("%s at %s: %w", descriptor.FileName, where, err)
}

// stripControl removes control characters, so that cached remote text cannot
// drive the terminal it is later printed on.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// safeVersion returns v when it is a plain version, else "".
func safeVersion(v string) string {
	if !versionRe.MatchString(v) {
		return ""
	}
	return v
}

func newRelease(r ghRelease, version string, assets map[string]CachedAsset) CachedRelease {
	return CachedRelease{
		Version: version, Tag: r.Tag, PublishedAt: r.PublishedAt, Prerelease: r.Prerelease, Assets: assets,
	}
}

// assetsFor maps platform to package for name's packages on r. Assets of
// other plugins, and those without an https URL, are ignored.
func assetsFor(name string, r ghRelease) map[string]CachedAsset {
	out := map[string]CachedAsset{}
	for _, a := range r.Assets {
		plugin, platform, ok := parseAssetName(a.Name)
		if !ok || plugin != name || !strings.HasPrefix(a.URL, httpsPrefix) {
			continue
		}
		out[platform] = CachedAsset{Name: a.Name, URL: a.URL, SHA256: digestHex(a.Digest)}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func digestHex(digest string) string {
	hex, ok := strings.CutPrefix(digest, digestPrefix)
	if !ok || !sha256Re.MatchString(hex) {
		return ""
	}
	return hex
}

func assetPlugin(asset string) (string, bool) {
	name, _, ok := parseAssetName(asset)
	return name, ok
}

// parseAssetName splits golem-plugin-<name>-<os>-<arch>.tar.gz.
func parseAssetName(asset string) (name, platform string, ok bool) {
	rest, ok := strings.CutPrefix(asset, assetPrefix)
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutSuffix(rest, assetSuffix)
	if !ok {
		return "", "", false
	}
	parts := strings.Split(rest, "-")
	if len(parts) < 3 {
		return "", "", false
	}
	goos, goarch := parts[len(parts)-2], parts[len(parts)-1]
	name = strings.Join(parts[:len(parts)-2], "-")
	if !pluginNameRe.MatchString(name) || !platformPartRe.MatchString(goos) || !platformPartRe.MatchString(goarch) {
		return "", "", false
	}
	return name, goos + "/" + goarch, true
}

// pluginsFrom lists the descriptor's plugins, else the names on rels' assets.
func pluginsFrom(d *descriptor.Repo, rels []ghRelease) []CachedPlugin {
	if d != nil {
		out := make([]CachedPlugin, len(d.Plugins))
		for i, p := range d.Plugins {
			out[i] = CachedPlugin{Name: p.Name, ShortDescription: stripControl(p.ShortDescription), TagPattern: p.TagPattern}
		}
		return out
	}
	var names []string
	for _, r := range rels {
		for _, a := range r.Assets {
			if name, ok := assetPlugin(a.Name); ok && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return namesToPlugins(names)
}

func namesToPlugins(names []string) []CachedPlugin {
	out := make([]CachedPlugin, len(names))
	for i, n := range names {
		out[i] = CachedPlugin{Name: n}
	}
	return out
}

func findPlugin(d *descriptor.Repo, name string) (*descriptor.Plugin, bool) {
	if d == nil {
		return nil, false
	}
	return d.Find(name)
}
