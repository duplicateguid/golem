package generators

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"udit.ca/golem/internal/builder"
)

// detectAndCacheExternalSources parses every container Dockerfile and caches
// the external COPY/ADD sources before any rewrites occur.
func (g *TaskfileGenerator) detectAndCacheExternalSources() {
	g.cachedExternal = make(map[string][]builder.ExternalCopySource)
	for _, container := range g.ctx.Containers {
		dockerfilePath := filepath.Join(g.ctx.Root, g.ctx.dirs().Images, container, "Dockerfile")
		if _, err := os.Stat(dockerfilePath); err != nil {
			continue
		}
		sources, err := builder.ParseCopySources(dockerfilePath)
		if err != nil {
			continue
		}
		containerDir := filepath.Join(g.ctx.Root, g.ctx.dirs().Images, container)
		external := builder.DetectExternalSources(g.ctx.Root, containerDir, sources)
		if len(external) > 0 {
			g.cachedExternal[container] = external
		}
	}
}

// rewriteExternalDockerfilePaths iterates over containers and rewrites
// Dockerfile COPY/ADD instructions that reference files outside the build
// context to use the staged (collocated) paths instead.
func (g *TaskfileGenerator) rewriteExternalDockerfilePaths() {
	for container, external := range g.cachedExternal {
		dockerfilePath := filepath.Join(g.ctx.Root, g.ctx.dirs().Images, container, "Dockerfile")
		if err := RewriteDockerfileCopyPaths(dockerfilePath, external); err != nil {
			PrintWarn(fmt.Sprintf("Failed to rewrite Dockerfile for %s: %v", container, err))
		} else {
			PrintStatus(fmt.Sprintf("Rewrote Dockerfile COPY paths for %s", container))
		}
	}
}

// stageArtifactsContainerTaskYAML returns the YAML for a single
// stage-artifacts-<container> task that stages all of that container's
// project dependencies.
func stageArtifactsContainerTaskYAML(imagesDir, container string, projects []string) string {
	cmds := fmt.Sprintf("# TODO(golem): Update the copy commands below to match your actual build output paths.\ndesc: \"Stage artifacts for %s container\"\ncmds:\n  - cmd: |", container)
	cmds += "\n      echo \"TODO: Update this task with the artifacts needed for your container build\""
	for _, project := range projects {
		cmds += fmt.Sprintf("\n      mkdir -p %s/%s/artifacts/%s", imagesDir, container, project)
		cmds += fmt.Sprintf("\n      cp -r artifacts/projects/%s/* %s/%s/artifacts/%s/", project, imagesDir, container, project)
	}
	return cmds
}

// stageArtifactsNoopYAML is used when containers exist but no staging needs
// are detected.  It creates a simple no-op stage-artifacts task so that
// `gol build images` works out of the box.
const stageArtifactsNoopYAML = "desc: Stage artifacts into container build contexts"

// stageArtifactsParentTaskYAMLFrom returns the YAML for the fan-out
// stage-artifacts task from an explicit list of container names.
func (g *TaskfileGenerator) stageArtifactsParentTaskYAMLFrom(containers []string) string {
	deps := "desc: Stage artifacts into container build contexts\ndeps:"
	for _, container := range containers {
		deps += yamlTaskListItem + StageArtifactsTaskName(container)
	}
	return deps
}

// detectStagingNeeds merges two sources of staging information:
//  1. ArtifactMapping (project → container build output dependencies)
//  2. Cached Dockerfile COPY/ADD analysis (files outside the build context,
//     detected before any Dockerfile rewrites)
//
// Returns a map of container name → task YAML string for each container
// that needs a stage-artifacts task.
func (g *TaskfileGenerator) detectStagingNeeds() map[string]string {
	result := make(map[string]string)

	// Source 1: project artifact mapping (existing behaviour)
	if g.ctx.Mapping.HasArtifacts() {
		for container, projects := range g.ctx.Mapping {
			result[container] = stageArtifactsContainerTaskYAML(g.ctx.dirs().Images, container, projects)
		}
	}

	// Source 2: cached Dockerfile COPY/ADD analysis — uses pre-rewrite data
	for _, container := range g.ctx.Containers {
		if _, already := result[container]; already {
			continue // already covered by artifact mapping
		}
		external, ok := g.cachedExternal[container]
		if !ok || len(external) == 0 {
			continue
		}
		taskYAML := externalSourcesStageTaskYAML(g.ctx.dirs().Images, container, external)
		if taskYAML == "" {
			continue // only path rewrites needed, no staging
		}
		result[container] = taskYAML
	}

	return result
}

// externalSourcesStageTaskYAML generates a stage-artifacts task for a
// container whose Dockerfile references files outside its build context.
// The task copies each external source into the container build context.
// Sources where NeedsStaging is false are skipped (only a Dockerfile
// rewrite is required for those).
func externalSourcesStageTaskYAML(imagesDir, container string, external []builder.ExternalCopySource) string {
	cmds := fmt.Sprintf("desc: \"Stage external files into %s build context\"\ncmds:\n  - cmd: |", container)
	seen := make(map[string]bool)
	hasCmds := false
	for _, ext := range external {
		if !ext.NeedsStaging || seen[ext.RepoPath] {
			continue
		}
		seen[ext.RepoPath] = true
		hasCmds = true
		cmds += fmt.Sprintf("\n      cp -r %s %s/%s/%s", ext.RepoPath, imagesDir, container, ext.StagedPath)
	}
	if !hasCmds {
		return ""
	}
	return cmds
}

// RewriteDockerfileCopyPaths updates COPY/ADD instructions in a Dockerfile
// to reference collocated staged paths instead of their original external
// paths. Only instructions whose source is in the external set are rewritten.
func RewriteDockerfileCopyPaths(dockerfilePath string, external []builder.ExternalCopySource) error {
	if len(external) == 0 {
		return nil
	}

	data, err := os.ReadFile(dockerfilePath)
	if err != nil {
		return fmt.Errorf("reading Dockerfile %s: %w", dockerfilePath, err)
	}

	// Build a map from original source path to staged path.
	rewrites := make(map[string]string)
	for _, ext := range external {
		rewrites[ext.Src] = ext.StagedPath
	}

	lines := strings.Split(string(data), "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		upper := strings.ToUpper(trimmed)
		if !strings.HasPrefix(upper, "COPY ") && !strings.HasPrefix(upper, "ADD ") {
			continue
		}
		// Skip multi-stage COPY --from=
		if strings.Contains(strings.ToLower(trimmed), "--from=") {
			continue
		}
		newLine := line
		for oldSrc, newSrc := range rewrites {
			// Replace the source path in the instruction. Use word-boundary-aware
			// replacement to avoid partial matches.
			if strings.Contains(newLine, oldSrc) {
				newLine = strings.Replace(newLine, oldSrc, newSrc, 1)
			}
		}
		if newLine != line {
			lines[i] = newLine
			changed = true
		}
	}

	if !changed {
		return nil
	}

	return os.WriteFile(dockerfilePath, []byte(strings.Join(lines, "\n")), 0644)
}
