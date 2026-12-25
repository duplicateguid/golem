package generators

import (
	"fmt"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// ciShape is one repo shape for the fat-orchestrator render matrix. The fat
// ci.yaml emits jobs conditionally on the detected shape, so the `needs:` wiring
// has to be asserted per shape rather than on a single representative render.
type ciShape struct {
	name       string
	projects   []string
	containers []string
	charts     []string
}

// context builds the WizardContext that renders this shape. Containers are
// mapped onto the projects when both exist so the render also exercises the
// DockerNeedsProjects branch.
func (s ciShape) context(t *testing.T) *WizardContext {
	t.Helper()
	mapping := make(ArtifactMapping)
	if len(s.containers) > 0 && len(s.projects) > 0 {
		for _, container := range s.containers {
			mapping[container] = s.projects
		}
	}
	return &WizardContext{
		Root:         t.TempDir(),
		Projects:     s.projects,
		Containers:   s.containers,
		Charts:       s.charts,
		Mapping:      mapping,
		MajorVersion: "4",
	}
}

// parseCIJobs parses a rendered fat ci.yaml and returns each job's `needs` list.
// Asserting on the parsed document rather than on raw substrings matters here:
// `needs: [set_version]` is emitted by more than one job, so a substring match
// cannot tell which job it belongs to.
func parseCIJobs(t *testing.T, content string) map[string][]string {
	t.Helper()
	var doc struct {
		Jobs map[string]struct {
			Needs any `yaml:"needs"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("rendered ci.yaml is not valid YAML: %v\n%s", err, content)
	}
	if len(doc.Jobs) == 0 {
		t.Fatalf("rendered ci.yaml declares no jobs:\n%s", content)
	}
	jobs := make(map[string][]string, len(doc.Jobs))
	for name, job := range doc.Jobs {
		jobs[name] = normalizeNeeds(job.Needs)
	}
	return jobs
}

// normalizeNeeds flattens the two forms GitHub accepts for `needs` — a bare
// scalar and a sequence — into a slice.
func normalizeNeeds(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []any:
		needs := make([]string, 0, len(typed))
		for _, entry := range typed {
			needs = append(needs, fmt.Sprint(entry))
		}
		return needs
	default:
		return nil
	}
}

// TestFatCIPublishReleaseNeedsBuildDocker locks in this: in the fat orchestrator
// (the `gol eject ci` output) publish_release must gate on build_docker,
// which is the sole producer of the `sbom-images` artifact the release job
// downloads. Without the dependency the two jobs start together and the download
// races the upload. This is the same defect once fixed in golem's own ci.yaml.
//
// Container-less repos never emit build_docker, so their needs must not name it.
func TestFatCIPublishReleaseNeedsBuildDocker(t *testing.T) {
	cases := []struct {
		shape ciShape
		want  []string
	}{
		{
			shape: ciShape{name: "projects and containers", projects: []string{"api"}, containers: []string{"runner"}},
			want:  []string{"set_version", "build_projects", "build_docker"},
		},
		{
			shape: ciShape{name: "containers only", containers: []string{"runner"}, charts: []string{"my-chart"}},
			want:  []string{"set_version", "build_docker"},
		},
		{
			shape: ciShape{name: "projects only", projects: []string{"api"}, charts: []string{"my-chart"}},
			want:  []string{"set_version", "build_projects"},
		},
		{
			shape: ciShape{name: "charts only", charts: []string{"my-chart"}},
			want:  []string{"set_version"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.shape.name, func(t *testing.T) {
			jobs := parseCIJobs(t, renderFatCI(t, tc.shape.context(t)))
			got, ok := jobs["publish_release"]
			if !ok {
				t.Fatal("rendered ci.yaml has no publish_release job")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("publish_release needs = %v, want %v", got, tc.want)
			}
		})
	}
}

// ciShapeMatrix enumerates every projects/containers/charts combination the fat
// orchestrator can render.
func ciShapeMatrix() []ciShape {
	var shapes []ciShape
	for _, projects := range []bool{false, true} {
		for _, containers := range []bool{false, true} {
			for _, charts := range []bool{false, true} {
				shape := ciShape{name: fmt.Sprintf("projects=%t/containers=%t/charts=%t", projects, containers, charts)}
				if projects {
					shape.projects = []string{"api"}
				}
				if containers {
					shape.containers = []string{"runner"}
				}
				if charts {
					shape.charts = []string{"my-chart"}
				}
				shapes = append(shapes, shape)
			}
		}
	}
	return shapes
}

// TestFatCINeedsReferentialIntegrity is the anti-drift guard for that. The
// `needs:` entry naming build_docker and the conditional that decides whether
// build_docker is emitted at all must never disagree: naming a job that was not
// emitted makes GitHub reject the whole workflow, and omitting it reintroduces
// the SBOM race. Asserted over the full shape matrix, in both directions.
func TestFatCINeedsReferentialIntegrity(t *testing.T) {
	for _, shape := range ciShapeMatrix() {
		t.Run(shape.name, func(t *testing.T) {
			jobs := parseCIJobs(t, renderFatCI(t, shape.context(t)))
			assertNeedsResolve(t, jobs)
			assertPublishReleaseGatesOnDocker(t, jobs)
		})
	}
}

// assertNeedsResolve fails if any job depends on a job the render did not emit.
// GitHub rejects such a workflow at validation time, so no consumer repo would
// run CI at all.
func assertNeedsResolve(t *testing.T, jobs map[string][]string) {
	t.Helper()
	for job, needs := range jobs {
		for _, need := range needs {
			if _, ok := jobs[need]; !ok {
				t.Errorf("job %q needs %q, which is not emitted (jobs: %v)", job, need, jobNames(jobs))
			}
		}
	}
}

// assertPublishReleaseGatesOnDocker asserts the invariant: publish_release
// depends on build_docker exactly when build_docker exists.
func assertPublishReleaseGatesOnDocker(t *testing.T, jobs map[string][]string) {
	t.Helper()
	needs, ok := jobs["publish_release"]
	if !ok {
		t.Fatal("rendered ci.yaml has no publish_release job")
	}
	_, dockerEmitted := jobs["build_docker"]
	gated := contains(needs, "build_docker")
	if dockerEmitted && !gated {
		t.Errorf("build_docker is emitted but publish_release does not depend on it (needs: %v)", needs)
	}
	if !dockerEmitted && gated {
		t.Errorf("publish_release depends on build_docker, which is not emitted (needs: %v)", needs)
	}
}

func jobNames(jobs map[string][]string) []string {
	names := make([]string, 0, len(jobs))
	for name := range jobs {
		names = append(names, name)
	}
	return names
}
