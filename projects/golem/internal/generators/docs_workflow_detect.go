package generators

// This file finds a documentation workflow the repository already has under a
// name of its own, so golem does not add a second one.

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// reusableDocsWorkflow is the file name of golem's reusable docs workflow.
const reusableDocsWorkflow = "golem-docs.yaml"

// pagesActions are the actions a workflow deploys GitHub Pages with.
var pagesActions = []string{"actions/deploy-pages", "actions/upload-pages-artifact"}

// workflowUses is the part of a workflow that says what its jobs run.
type workflowUses struct {
	Jobs map[string]struct {
		Uses  string `yaml:"uses"`
		Steps []struct {
			Uses string `yaml:"uses"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// ownDocsWorkflow returns the name of the workflow that already is the docs
// workflow of the repository at root, or "" when there is none or the
// repository has golem's documentation.yaml, which golem then goes on managing.
func ownDocsWorkflow(root string) string {
	wfDir := filepath.Join(root, ghWorkflowsDir)
	if FileExists(filepath.Join(wfDir, docsWorkflowFile)) {
		return ""
	}
	for _, name := range listWorkflowFiles(wfDir) {
		if publishesDocs(filepath.Join(wfDir, name)) {
			return name
		}
	}
	return ""
}

// publishesDocs reports whether the workflow at file calls golem's reusable
// docs workflow or deploys GitHub Pages. A file that cannot be read or parsed
// does neither.
func publishesDocs(file string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	var workflow workflowUses
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		return false
	}
	for _, job := range workflow.Jobs {
		if path.Base(actionName(job.Uses)) == reusableDocsWorkflow {
			return true
		}
		for _, step := range job.Steps {
			if slices.Contains(pagesActions, actionName(step.Uses)) {
				return true
			}
		}
	}
	return false
}

// actionName returns the `uses` value without its ref.
func actionName(uses string) string {
	name, _, _ := strings.Cut(uses, "@")
	return name
}
