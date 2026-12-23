package deploy

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// profile holds the --profile flag value: the named per-cluster override layer
// applied on top of the cluster's default layer.
var profile string

// configActiveCluster resolves the active cluster from config. Overridable in
// tests.
var configActiveCluster = config.ActiveCluster

// Profile returns the current --profile flag value.
func Profile() string {
	return profile
}

// chartsDirName is the repo-relative directory whose subdirectories name the
// charts a deploy installs. It is the same closed set the generators use, which
// is what makes override resolution answerable without contacting a cluster.
const chartsDirName = "helm-charts"

// profilePreview is the resolved override-profile state behind a single `--plan`
// render. It exists so the resolution happens exactly once and is then consumed
// twice: by the stage-applicability labels on the numbered plan rows, and by the
// override section printed beneath them.
//
// Resolving once is not an optimisation. The rows claim which stage a profile
// reaches and the section lists the files it would apply; if those were derived
// from two independent resolutions, a single plan could contradict itself.
type profilePreview struct {
	// clusterName is the cluster the preview resolved against, or "" when none
	// could be resolved (a plan never requires one).
	clusterName string
	// sections holds the per-chart rendered output, in chart order.
	sections []string
	// resolved counts the override files found across every previewed chart.
	resolved int
}

// renders reports whether the override section will be printed — which is also
// exactly the condition under which the plan rows carry profile labels.
//
// The predicate is deliberately "a profile was named OR any override file
// resolved", not merely "a profile was named". Override files under the default
// layer apply with no --profile at all; labelling only the named-profile case
// would print a section listing files that really are passed to Helm above rows
// that say nothing about which stage applies them.
func (p profilePreview) renders() bool {
	return p.clusterName != "" && (profile != "" || p.resolved > 0)
}

// buildProfilePreview resolves the override tree for the previewed charts
// without writing anything. An empty charts slice previews every chart in
// helm-charts/.
//
// The override tree is validated first, against the full chart set rather than
// the previewed scope: a profile that does not exist, contributes nothing, or
// holds a file belonging to no chart is a hard error here, not a plan that
// quietly reports no overrides. Validating before resolving is what puts the
// error ahead of every Helm invocation.
//
// The validation is validateOverrideTree, the same call every deploy surface
// that installs from helm-charts/ makes, so a plan and a real deploy of the same
// tree fail with byte-identical errors. The one exception is
// 'deploy chart --repo', documented at validateInstallProfile.
//
// It is strictly read-only.
func buildProfilePreview(repoRoot string, charts []string) (profilePreview, error) {
	clusterName := planCluster()
	if clusterName == "" {
		return profilePreview{}, nil
	}

	if err := validateOverrideTree(repoRoot, clusterName, profile); err != nil {
		return profilePreview{}, err
	}

	known := chartNames(repoRoot)

	if len(charts) == 0 {
		charts = known
	}

	sections, resolved, err := profileSections(repoRoot, clusterName, charts)
	if err != nil {
		return profilePreview{}, err
	}
	return profilePreview{clusterName: clusterName, sections: sections, resolved: resolved}, nil
}

// validateOverrideTree checks the override tree beneath repoRoot for
// (clusterName, profileName) against the closed chart set under helm-charts/: an
// unknown profile, a profile contributing no override file, and any file in a
// layer directory that belongs to no chart are all hard errors.
//
// It is the single validation shared by --plan and by every deploy surface
// that installs charts from helm-charts/ — 'deploy', 'deploy charts' and a local
// 'deploy chart <name>'. A real deploy used to check only that the profile
// directory existed and was non-empty, so a typo in an override file name
// failed under --plan and deployed silently without it: the one chart kept its
// own values while the profile applied to every other chart, exit 0.
func validateOverrideTree(repoRoot, clusterName, profileName string) error {
	return chartprofile.Validate(repoRoot, clusterName, profileName, chartNames(repoRoot))
}

// validateDeployOverrides runs validateOverrideTree for the working directory.
// The root 'deploy' calls it before its build stage, so a broken override tree
// fails in seconds rather than after a full build and image push.
func validateDeployOverrides(clusterName string) error {
	workDir, err := osGetwd()
	if err != nil {
		return fmt.Errorf(errGetWd, err)
	}
	return validateOverrideTree(workDir, clusterName, profile)
}

// renderProfilePreview writes the override-profile section for an already
// resolved preview: for each chart in scope, the ordered override files that
// would become Helm `-f` arguments and the values those files merge to.
//
// The section is what makes a layered deploy reviewable before it takes effect.
// Without it, a profile that forgets to null out a block it no longer wants
// still produces a successful deploy with valid Helm output and misconfigured
// infrastructure — nothing distinguishes it from a correct one.
func renderProfilePreview(out io.Writer, p profilePreview) {
	if p.clusterName == "" {
		renderNoClusterNote(out)
		return
	}
	if !p.renders() {
		return
	}
	renderProfileHeader(out, p.clusterName)
	for _, section := range p.sections {
		_, _ = fmt.Fprint(out, section)
	}
}

// renderProfilePlan resolves and renders the override-profile section in one
// step, for callers that do not also need the preview to label plan rows.
func renderProfilePlan(out io.Writer, repoRoot string, charts []string) error {
	preview, err := buildProfilePreview(repoRoot, charts)
	if err != nil {
		return err
	}
	renderProfilePreview(out, preview)
	return nil
}

// planCluster resolves the cluster a plan should preview: --cluster when given,
// otherwise the active cluster from config. A plan never requires a cluster to
// be configured, so an empty result is a valid outcome rather than an error.
func planCluster() string {
	if cluster != "" {
		return cluster
	}
	return configActiveCluster()
}

// renderNoClusterNote explains why no override section follows. It stays silent
// unless a profile was explicitly requested, so plans for repos that use no
// profiles are unchanged.
func renderNoClusterNote(out io.Writer) {
	if profile == "" {
		return
	}
	_, _ = fmt.Fprintf(out, "\nOverride profile: %s\n", profile)
	_, _ = fmt.Fprintf(out, "  cannot resolve override files: no cluster — use --cluster or set active-cluster in config\n")
}

// renderProfileHeader prints the section header naming the profile, the cluster
// and the directories that make up the layering, in application order.
func renderProfileHeader(out io.Writer, clusterName string) {
	name := profileDisplayName()
	_, _ = fmt.Fprintf(out, "\nOverride profile: %s (cluster: %s)\n", name, clusterName)
	_, _ = fmt.Fprintf(out, "  applied in order: %s/", chartprofile.Dir(clusterName, chartprofile.DefaultProfile))
	if name != chartprofile.DefaultProfile {
		_, _ = fmt.Fprintf(out, " then %s/", chartprofile.Dir(clusterName, name))
	}
	_, _ = fmt.Fprintln(out)
}

// profileDisplayName is the profile name shown to the user. An unset --profile
// still resolves the cluster's default layer, so it displays as "default"
// rather than as an empty string.
func profileDisplayName() string {
	if profile == "" {
		return chartprofile.DefaultProfile
	}
	return profile
}

// profileSections renders one section per chart and reports how many override
// files resolved in total, so the caller can stay silent when a plan has nothing
// to say about overrides.
func profileSections(repoRoot, clusterName string, charts []string) ([]string, int, error) {
	sections := make([]string, 0, len(charts))
	resolved := 0
	for _, chart := range charts {
		files, err := chartprofile.Resolve(repoRoot, clusterName, profile, chart)
		if err != nil {
			return nil, 0, err
		}
		resolved += len(files)

		section, err := renderChartSection(repoRoot, chart, files)
		if err != nil {
			return nil, 0, err
		}
		sections = append(sections, section)
	}
	return sections, resolved, nil
}

// renderChartSection renders one chart's resolved files and merged values.
func renderChartSection(repoRoot, chart string, files []chartprofile.File) (string, error) {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "\n  %s\n", chart)

	if len(files) == 0 {
		_, _ = fmt.Fprintf(&b, "    override files: none — chart installs with its own values\n")
		return b.String(), nil
	}

	_, _ = fmt.Fprintf(&b, "    override files (helm -f order):\n")
	for i, f := range files {
		_, _ = fmt.Fprintf(&b, "      %d. %s [%s]\n", i+1, f.Path, f.Layer)
	}

	merged, err := chartprofile.Merge(repoRoot, files)
	if err != nil {
		return "", err
	}
	rendered, err := chartprofile.RenderValues(merged)
	if err != nil {
		return "", err
	}
	if rendered == "" {
		_, _ = fmt.Fprintf(&b, "    merged values: none — every override file is empty\n")
		return b.String(), nil
	}

	_, _ = fmt.Fprintf(&b, "    merged values:\n%s", indentLines(rendered, "      "))
	if err := renderCancelledNulls(&b, repoRoot, files); err != nil {
		return "", err
	}
	return b.String(), nil
}

// renderCancelledNulls warns about every `key: null` a later layer cancels.
// The merged values above show what the override files add up to, and
// in this case they show exactly what the operator intended. When the later
// value is a map, Helm then restores the chart's own defaults beneath the key,
// including keys no override file mentions, and nothing else in the plan would
// say so. A later scalar or list replaces the key instead, so the warning says
// only that the key is not deleted.
//
// It is a warning, not an error: the configuration is legal and may be meant.
func renderCancelledNulls(b *strings.Builder, repoRoot string, files []chartprofile.File) error {
	cancelled, err := chartprofile.CancelledNulls(repoRoot, files)
	if err != nil {
		return err
	}
	for _, c := range cancelled {
		_, _ = fmt.Fprintf(b, "    warning: %s is set to null in %s\n", c.Path, c.NullFile)
		_, _ = fmt.Fprintf(b, "      but set again in %s, which cancels the deletion:\n", c.OverrideFile)
		_, _ = fmt.Fprintf(b, "      %s\n", cancelledNullConsequence(c))
	}
	return nil
}

// cancelledNullConsequence states what a cancelled null means at install time.
func cancelledNullConsequence(c chartprofile.CancelledNull) string {
	if c.RestoresDefaults {
		return "Helm restores the chart's own defaults beneath " + c.Path
	}
	return c.Path + " is replaced by the later value, not deleted"
}

// indentLines prefixes every non-empty line of text with prefix.
func indentLines(text, prefix string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	var b strings.Builder
	for _, line := range lines {
		if line == "" {
			_, _ = fmt.Fprintln(&b)
			continue
		}
		_, _ = fmt.Fprintf(&b, "%s%s\n", prefix, line)
	}
	return b.String()
}

// chartNames lists the charts a deploy would install: the subdirectories of
// helm-charts/, in directory order. A missing helm-charts/ directory yields no charts,
// which a plan reports as having nothing to preview rather than as an error.
func chartNames(repoRoot string) []string {
	entries, err := os.ReadDir(filepath.Join(repoRoot, chartsDirName))
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}
