package toolreq

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"text/template"
)

// Platform is the OS/architecture a hint is rendered for.
type Platform struct {
	OS   string
	Arch string
}

// CurrentPlatform is the platform this binary runs on.
func CurrentPlatform() Platform {
	return Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// pluginPlatforms are the platforms the prebuilt `tools` plugin is published
// for. It matches the published golem binary (linux/amd64); everywhere else the
// hint offers only the manual download.
var pluginPlatforms = map[Platform]bool{
	{OS: "linux", Arch: "amd64"}: true,
}

// PluginAvailable reports whether `gol plugin install tools` can install a
// prebuilt plugin on p.
func PluginAvailable(p Platform) bool { return pluginPlatforms[p] }

// HintOptions selects how a remediation hint is rendered.
type HintOptions struct {
	// Platform selects the asset names and whether the plugin line is offered.
	Platform Platform
	// CI adds the runner-image guidance: CI never installs at runtime.
	CI bool
}

// CIImageHint is the CI-only remediation line.
const CIImageHint = "in CI: bake it into containers/golem-runner (CI never installs tools at runtime)"

// PluginInstallCommand renders the plugin remediation for bins.
func PluginInstallCommand(bins []string) string {
	return "gol plugin install tools && gol tools install " + strings.Join(bins, " ")
}

// The pieces of the manual-download lines of [Hint].
const (
	manualContinuation = "  or download manually: "
	manualNoteFormat   = "(then extract `%s` onto your PATH)"
)

// Hint renders the one remediation shared by the local warning, the CI error
// and `gol preflight --json`, so the three can never disagree:
//
//	→ gol plugin install tools && gol tools install <bins>
//	  or download manually: gh release download <tag-of-Min> --repo <repo> --pattern '<asset>' (then extract `<bin>` onto your PATH)
//
// The manual line is a download STARTING POINT: it fetches the release archive
// of the minimum and does not extract or install anything, so the trailing note
// says what is left to do.
//
// The plugin line is omitted on platforms the plugin is not published for, and
// CI appends [CIImageHint]. It returns "" for no requirements.
func Hint(reqs []Requirement, opts HintOptions) string {
	if len(reqs) == 0 {
		return ""
	}
	lines := make([]string, 0, len(reqs)+2)
	manualPrefix := "→ download manually: "
	if PluginAvailable(opts.Platform) {
		bins := make([]string, 0, len(reqs))
		for _, r := range reqs {
			bins = append(bins, r.Binary)
		}
		lines = append(lines, "→ "+PluginInstallCommand(bins))
		manualPrefix = manualContinuation
	}
	for _, r := range reqs {
		note := fmt.Sprintf(manualNoteFormat, r.Binary)
		lines = append(lines, manualPrefix+ManualCommand(r, opts.Platform)+" "+note)
		manualPrefix = manualContinuation
	}
	if opts.CI {
		lines = append(lines, "  → "+CIImageHint)
	}
	return strings.Join(lines, "\n")
}

// ManualCommand renders the copy-pasteable download of r's MINIMUM version for
// p: a `gh release download` of the release archive.
func ManualCommand(r Requirement, p Platform) string {
	data := r.assetData(p)
	asset, err := render(r.AssetPattern, data)
	if err != nil {
		return r.releasePage(data.Tag)
	}
	return fmt.Sprintf("gh release download %s --repo %s --pattern '%s'", data.Tag, r.Repo, asset)
}

// assetData is what AssetPattern templates can reference.
type assetData struct {
	// Version is the minimum version without a "v", e.g. "1.2.0".
	Version string
	// Tag is the upstream tag of that version, e.g. "v1.2.0".
	Tag string
	// OS and Arch are GOOS and GOARCH, which every release archive uses.
	OS   string
	Arch string
}

func (r Requirement) assetData(p Platform) assetData {
	return assetData{Version: r.Min, Tag: r.Tag(r.Min), OS: p.OS, Arch: p.Arch}
}

// releasePage is the fallback when a template cannot render: still actionable,
// never empty.
func (r Requirement) releasePage(tag string) string {
	return fmt.Sprintf("download %s from https://github.com/%s/releases/tag/%s", r.Binary, r.Repo, tag)
}

func render(pattern string, data assetData) (string, error) {
	tmpl, err := template.New("asset").Option("missingkey=error").Parse(pattern)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := tmpl.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}
