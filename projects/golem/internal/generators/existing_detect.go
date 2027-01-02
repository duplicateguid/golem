package generators

import (
	"os"
	"path/filepath"
	"strings"
)

// detectExisting populates ctx.Existing by checking for key files.
func (ctx *WizardContext) detectExisting(root string) {
	wfDir := filepath.Join(root, ghWorkflowsDir)

	ctx.Existing["Taskfile Generation"] = FileExists(filepath.Join(root, taskfileName(root)))
	ctx.Existing["CI Orchestrator"] = FileExists(filepath.Join(wfDir, ciWorkflowFile))
	ctx.Existing["Build Projects"] = FileExists(filepath.Join(wfDir, "build_projects.yaml")) ||
		ciWorkflowReferences(wfDir, "golem-build-projects.yaml")
	ctx.Existing["Build Containers"] = FileExists(filepath.Join(wfDir, "build_docker.yaml")) ||
		ciWorkflowReferences(wfDir, "golem-build-docker.yaml")
	ctx.Existing["Build Helm Charts"] = FileExists(filepath.Join(wfDir, "build_helm.yaml")) ||
		ciWorkflowReferences(wfDir, "golem-build-helm.yaml")
	ctx.Existing["GitHub Pages Workflow"] = FileExists(filepath.Join(wfDir, docsWorkflowFile)) ||
		ownDocsWorkflow(root) != ""
	ctx.Existing["Documentation"] = DirExists(filepath.Join(root, "docs"))

	// .gitignore is "existing" if it already contains all required entries
	gitignorePath := filepath.Join(root, gitignoreFile)
	if FileExists(gitignorePath) {
		data, err := os.ReadFile(gitignorePath)
		if err == nil {
			content := string(data)
			allPresent := true
			for _, entry := range requiredGitignoreEntries {
				if !containsLine(content, entry) {
					allPresent = false
					break
				}
			}
			ctx.Existing[".gitignore Updates"] = allPresent
		}
	}
}

func ciWorkflowReferences(wfDir, reference string) bool {
	data, err := os.ReadFile(filepath.Join(wfDir, ciWorkflowFile))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), reference)
}
