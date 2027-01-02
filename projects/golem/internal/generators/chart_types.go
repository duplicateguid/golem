package generators

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const (
	chartMetadataFile = "Chart.yaml"
	chartTypeLibrary  = "library"
)

// deployableCharts returns the charts of ctx.Charts that can be installed and
// tested: every one whose Chart.yaml does not declare `type: library`.
func (ctx *WizardContext) deployableCharts() []string {
	chartsDir := filepath.Join(ctx.Root, ctx.dirs().HelmCharts)
	var charts []string
	for _, chart := range ctx.Charts {
		if !isLibraryChart(filepath.Join(chartsDir, chart)) {
			charts = append(charts, chart)
		}
	}
	return charts
}

// isLibraryChart reports whether the chart in chartDir is a library chart. A
// chart whose Chart.yaml cannot be read or parsed is not taken for one.
func isLibraryChart(chartDir string) bool {
	data, err := os.ReadFile(filepath.Join(chartDir, chartMetadataFile))
	if err != nil {
		return false
	}
	var metadata struct {
		Type string `yaml:"type"`
	}
	if err := yaml.Unmarshal(data, &metadata); err != nil {
		return false
	}
	return metadata.Type == chartTypeLibrary
}
