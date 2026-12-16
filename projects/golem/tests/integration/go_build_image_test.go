//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// The repo used to name its Go build image in several places across two rolling
// tags, `latest` and `2-latest`, which drifted to different Go minors and left
// `task integration:local` red on a clean tree. There is now one pin,
// .github/go-build-image/Dockerfile, read through go-build-image.sh.
//
// These tests hold the three properties that arrangement needs: the reader
// refuses anything that can move, apart from the <MAJOR>-latest tags this
// repository's own registry publishes; nothing restates an image reference
// instead of reading the pin; and every consumer actually reads it.

const (
	goBuildImageScript = "go-build-image.sh"
	// goBuildImageRepo is the Go build image's repository, without registry
	// host or tag.
	goBuildImageRepo = "golem/build-go"
)

func TestGoBuildImageScriptRefusesRollingPins(t *testing.T) {
	script := guardScript(t, goBuildImageScript)

	const (
		repo  = "registry.example.com/team/go"
		ownGo = builder.ImageRegistryPrefix + "build-go"
	)
	cases := []struct {
		name string
		// body is the pin file's content; empty means the file does not exist.
		body string
		want string
	}{
		{name: "version tag", body: "# comment\nFROM " + repo + ":2.2.63\n", want: repo + ":2.2.63"},
		{name: "digest", body: "FROM " + repo + "@sha256:9a91ed17\n", want: repo + "@sha256:9a91ed17"},
		{name: "lowercase from", body: "from " + repo + ":2.2.63\n", want: repo + ":2.2.63"},
		{name: "latest", body: "FROM " + repo + ":latest\n"},
		{name: "major rolling", body: "FROM " + repo + ":2-latest\n"},
		{name: "minor rolling", body: "FROM " + repo + ":2.2-latest\n"},
		{name: "partial version", body: "FROM " + repo + ":2.2\n"},
		{name: "no tag", body: "FROM " + repo + "\n"},
		{name: "registry port without tag", body: "FROM localhost:5000/go\n"},
		{name: "no FROM", body: "# nothing pinned\n"},
		{name: "two FROMs", body: "FROM " + repo + ":2.2.63\nFROM " + repo + ":2.2.62\n"},
		{name: "missing file"},
		{name: "own registry major rolling", body: "FROM " + ownGo + ":1-latest\n", want: ownGo + ":1-latest"},
		{name: "own registry latest", body: "FROM " + ownGo + ":latest\n"},
		{name: "own registry minor rolling", body: "FROM " + ownGo + ":5.1-latest\n"},
		{name: "foreign owner with the own image name", body: "FROM ghcr.io/other/golem/build-go:1-latest\n"},
		{name: "owner that only shares the prefix", body: "FROM ghcr.io/duplicateguid/golemx:1-latest\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pin := filepath.Join(t.TempDir(), "Dockerfile")
			if tc.body != "" {
				if err := os.WriteFile(pin, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("bash", script, pin)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			got := strings.TrimSpace(string(out))

			if tc.want == "" {
				if err == nil {
					t.Fatalf("accepted %q; a pin that can move must be refused", got)
				}
				if got != "" {
					t.Fatalf("printed %q on failure; callers would read it as an image", got)
				}
				if !strings.Contains(stderr.String(), "go-build-image.sh:") {
					t.Fatalf("refusal must explain itself on stderr, got %q", stderr.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("refused a valid pin: %v\n%s", err, stderr.String())
			}
			if got != tc.want {
				t.Fatalf("printed %q, want %q", got, tc.want)
			}
		})
	}
}

// goImageRefRe matches a literal reference to the Go build image repository.
var goImageRefRe = regexp.MustCompile(regexp.QuoteMeta(goBuildImageRepo) + `[:@]`)

// TestGoImageRefPatternMatchesTheRealImage keeps the sweep below from passing
// only because the image was renamed away from the pattern.
func TestGoImageRefPatternMatchesTheRealImage(t *testing.T) {
	pin := readFile(t, filepath.Join(repoRootForGuards(t), ".github", "go-build-image", "Dockerfile"))
	for name, ref := range map[string]string{
		"builder.DefaultGoBuildImage":       builder.DefaultGoBuildImage,
		".github/go-build-image/Dockerfile": pin,
	} {
		if !goImageRefRe.MatchString(ref) {
			t.Errorf("%s does not match %s: %q", name, goImageRefRe, ref)
		}
	}
}

func TestGoBuildImageHasOneSource(t *testing.T) {
	root := repoRootForGuards(t)

	if out, err := exec.Command("bash", guardScript(t, goBuildImageScript)).CombinedOutput(); err != nil {
		t.Fatalf("the repository's own pin is refused: %v\n%s", err, out)
	}

	patterns := []string{
		".github/workflows/*.yml",
		".github/workflows/*.yaml",
		".github/scripts/*.sh",
		"tasks/*.yml",
		"taskfile.yml",
	}
	scanned := 0
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range matches {
			scanned++
			for i, line := range strings.Split(readFile(t, path), "\n") {
				if goImageRefRe.MatchString(line) {
					rel, _ := filepath.Rel(root, path)
					t.Errorf("%s:%d restates the Go build image instead of reading "+
						".github/go-build-image/Dockerfile through %s:\n  %s",
						rel, i+1, goBuildImageScript, strings.TrimSpace(line))
				}
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no files scanned; the patterns are wrong, not the repository")
	}
}

// TestGoBuildImageConsumersReadThePin covers the consumers that are not
// workflow steps; TestGoBuildImageWorkflowsResolveThePinBeforeUse and
// TestTaskfileReadsTheGoBuildImagePin decode the ones that are.
func TestGoBuildImageConsumersReadThePin(t *testing.T) {
	root := repoRootForGuards(t)

	cases := []struct {
		file string
		want string
		why  string
	}{
		{"taskfile.yml", `--build-image "{{.GO_BUILD_IMAGE}}"`,
			"build-cli must name the pinned image (ignored while it passes --local)"},
		{"tasks/integration.yml", "{{.GO_BUILD_IMAGE}}",
			"the integration containers must run in the pinned image"},
		{".github/scripts/run-helm-equivalence.sh", goBuildImageScript,
			"the helm-equivalence tier must default to the pin"},
	}
	for _, tc := range cases {
		t.Run(tc.file+" "+tc.want, func(t *testing.T) {
			if !strings.Contains(readFile(t, filepath.Join(root, tc.file)), tc.want) {
				t.Fatalf("%s does not contain %q: %s", tc.file, tc.want, tc.why)
			}
		})
	}
}

// goBuildImageEnv is the variable the resolver step exports for later steps.
const goBuildImageEnv = "GO_BUILD_IMAGE"

// TestGoBuildImageWorkflowsResolveThePinBeforeUse decodes each CI job that runs
// Go containers. A whole-file search for the resolver passed when the text
// survived only in a comment or in a step that never ran, while `docker run`
// used whatever $GO_BUILD_IMAGE happened to hold. The resolver must run
// unconditionally, fail the job when the pin is refused, and precede every
// step that reads the variable; the steps that build and test must read it; and
// nothing may rebind it.
func TestGoBuildImageWorkflowsResolveThePinBeforeUse(t *testing.T) {
	cases := []struct {
		file string
		job  string
		// consumers are steps that must run their Go container in the pin.
		consumers []string
	}{
		{"build_golem.yml", "build", []string{"Build bootstrap golem from source", "Compute version and build"}},
		{"integration_tests.yml", "integration", []string{"Run integration tests", "Run golden file tests"}},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			where := tc.file + " " + tc.job
			workflow := readWorkflowFile(t, tc.file)
			job, ok := workflow.Jobs[tc.job]
			if !ok {
				t.Fatalf("missing job %q in %s", tc.job, tc.file)
			}
			resolver := findJobStep(t, job, "the Go build image resolver", resolvesGoBuildImage)
			requireUnconditional(t, where, resolver)
			requireResolverFailsClosed(t, where, resolver.step)
			requireConsumersFollow(t, where, job, resolver, tc.consumers)

			for scope, env := range map[string]map[string]string{"workflow env": workflow.Env, "job env": job.Env} {
				if v, ok := env[goBuildImageEnv]; ok {
					t.Errorf("%s: %s binds %s=%q instead of reading the pin", where, scope, goBuildImageEnv, v)
				}
			}
		})
	}
}

// resolvesGoBuildImage matches the step that runs go-build-image.sh and
// exports its answer.
func resolvesGoBuildImage(s jobStep) bool {
	return commandsMention(s.commands(), ".github/scripts/"+goBuildImageScript)
}

// requireResolverFailsClosed checks the resolver assigns the script's output
// before exporting it, under `set -e`, so a refused pin stops the step instead
// of exporting an empty image name.
func requireResolverFailsClosed(t *testing.T, where string, s jobStep) {
	t.Helper()
	cmds := s.commands()
	want := []string{
		"set -euo pipefail",
		`image="$(.github/scripts/` + goBuildImageScript + `)"`,
		`echo "` + goBuildImageEnv + `=$image" >> "$GITHUB_ENV"`,
	}
	if !slices.Equal(cmds, want) {
		t.Errorf("%s: resolver %q runs %q, want exactly %q", where, s.label(), cmds, want)
	}
	if s.Shell != "bash" {
		t.Errorf("%s: resolver %q declares `shell: %s`, want bash", where, s.label(), s.Shell)
	}
}

// requireConsumersFollow checks no step reads GO_BUILD_IMAGE before the
// resolver sets it, no other step rebinds it, and each named consumer passes it
// to its Go container.
func requireConsumersFollow(t *testing.T, where string, job workflowJob, resolver indexedStep, consumers []string) {
	t.Helper()
	ref := `"$` + goBuildImageEnv + `"`
	for i, s := range job.Steps {
		if _, ok := s.Env[goBuildImageEnv]; ok {
			t.Errorf("%s: step %q rebinds %s in its env", where, s.label(), goBuildImageEnv)
		}
		if i != resolver.index && commandsMention(s.commands(), goBuildImageEnv+"=") {
			t.Errorf("%s: step %q assigns %s; only %q may", where, s.label(), goBuildImageEnv, resolver.step.label())
		}
		if i < resolver.index && stepMentions(s, goBuildImageEnv) {
			t.Errorf("%s: step %q reads %s before %q sets it", where, s.label(), goBuildImageEnv, resolver.step.label())
		}
	}
	for _, name := range consumers {
		consumer := findJobStep(t, job, "a Go build image consumer", stepNamed(name))
		requireUnconditional(t, where, consumer)
		if !slices.ContainsFunc(consumer.step.commands(), func(c string) bool {
			return (strings.HasPrefix(c, "docker run ") || strings.HasPrefix(c, "gol build go ")) &&
				slices.Contains(strings.Fields(c), ref)
		}) {
			t.Errorf("%s: step %q no longer runs its Go container in %s", where, name, ref)
		}
	}
}

// stepMentions reports whether any part of the step that GitHub evaluates, its
// condition, its inputs or its script, names the variable in any form.
func stepMentions(s jobStep, name string) bool {
	if strings.Contains(s.If, name) || commandsMention(s.commands(), name) {
		return true
	}
	for _, v := range s.With {
		if strings.Contains(v, name) {
			return true
		}
	}
	return false
}

// TestTaskfileReadsTheGoBuildImagePin decodes the root taskfile's
// GO_BUILD_IMAGE var: every local build and test task reads the image from it,
// so it must be the pin script's output, not a literal.
func TestTaskfileReadsTheGoBuildImagePin(t *testing.T) {
	var taskfile struct {
		Vars map[string]any `yaml:"vars"`
	}
	path := filepath.Join(repoRootForGuards(t), "taskfile.yml")
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &taskfile); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	v, ok := taskfile.Vars[goBuildImageEnv].(map[string]any)
	if !ok {
		t.Fatalf("taskfile.yml var %s = %#v, want `sh: .github/scripts/%s --prefer-local`", goBuildImageEnv, taskfile.Vars[goBuildImageEnv], goBuildImageScript)
	}
	if got, want := v["sh"], ".github/scripts/"+goBuildImageScript+" --prefer-local"; got != want || len(v) != 1 {
		t.Fatalf("taskfile.yml var %s = %#v, want only sh: %s", goBuildImageEnv, v, want)
	}
}

// TestGoBuildImageScriptPrefersLocalCopy covers --prefer-local: an own-registry
// pin is swapped for its localhost/ copy only when docker reports that copy,
// and a foreign pin is never swapped.
func TestGoBuildImageScriptPrefersLocalCopy(t *testing.T) {
	script := guardScript(t, goBuildImageScript)
	const (
		ownPin     = builder.ImageRegistryPrefix + "build-go:1-latest"
		localCopy  = "localhost/build-go:1-latest"
		foreignPin = "registry.example.com/team/go:2.2.63"
	)
	cases := []struct {
		name    string
		pin     string
		args    []string
		present string // the one image the fake docker reports; "" for none
		want    string
	}{
		{"local copy used", ownPin, []string{"--prefer-local"}, localCopy, localCopy},
		{"no local copy", ownPin, []string{"--prefer-local"}, "", ownPin},
		{"flag absent", ownPin, nil, localCopy, ownPin},
		{"foreign pin kept", foreignPin, []string{"--prefer-local"}, "localhost/team/go:2.2.63", foreignPin},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pin := filepath.Join(dir, "Dockerfile")
			if err := os.WriteFile(pin, []byte("FROM "+tc.pin+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			fake := "#!/bin/sh\nfor a; do last=\"$a\"; done\n[ -n \"" + tc.present + "\" ] && [ \"$last\" = \"" + tc.present + "\" ]\n"
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o700); err != nil {
				t.Fatal(err)
			}
			args := append([]string{script}, tc.args...)
			cmd := exec.Command("bash", append(args, pin)...)
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("script failed: %v", err)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Fatalf("printed %q, want %q", got, tc.want)
			}
		})
	}
}
