package test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
	"gopkg.in/yaml.v3"
)

// Helm and Kubernetes identifiers used to locate a release's test pods.
const (
	helmHookAnnotation       = "helm.sh/hook"
	helmHookWeightAnnotation = "helm.sh/hook-weight"
	helmHookTest             = "test"
	helmHookTestSuccess      = "test-success"
	helmFilterName           = "name"
	helmFilterNotName        = "!name"
	hookKindPod              = "Pod"
	hookKindJob              = "Job"
	jobNameLabel             = "job-name"
	podLogsHeader            = "POD LOGS: %s\n"
	podNamesJSONPath         = "jsonpath={.items[*].metadata.name}"
)

// errNoJobPods reports a Job-based test hook whose pods no longer exist.
var errNoJobPods = errors.New("no pods found (they may have been deleted by the hook-delete-policy)")

// tscCommandOutputFn runs a command and returns its captured stdout. It is a
// seam so tests can fake `helm get hooks` and `kubectl get pods`.
var tscCommandOutputFn = commandOutput

// testHook is a single Helm test hook resource of a release.
type testHook struct {
	Kind      string
	Name      string
	Namespace string
	Weight    int
}

func (h testHook) String() string {
	return h.Kind + "/" + h.Name
}

// hookManifest is the subset of a rendered hook manifest golem reads.
type hookManifest struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
}

// commandOutput runs name with args and returns stdout, folding stderr into
// the error so a failure explains itself.
func commandOutput(name string, args ...string) ([]byte, error) {
	out, err := exec.Command(name, args...).Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(bytes.TrimSpace(exitErr.Stderr)) > 0 {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return out, toolexec.Explain(name, err)
}

// collectTestLogs prints the logs of every test pod of release, including
// every pod of a Job-based (e.g. indexed or sharded) test hook.
//
// `helm test --logs` only fetches logs from a Pod named exactly like the hook
// resource, so it fails (Helm 3) or prints nothing (Helm 4) for Job hooks.
// Every failure here is a warning: log collection must never mask or replace
// the helm test result.
//
// releaseNamespace is where the release lives; a hook that names its own
// namespace keeps it.
func collectTestLogs(release, kubeContext, releaseNamespace string, filters []string) {
	hooks, err := discoverTestHooks(release, kubeContext, releaseNamespace)
	if err != nil {
		cmdlog.Printf("warning: could not discover test hooks for release %s: %v\n", release, err)
		return
	}
	for _, hook := range filterHooks(hooks, filters) {
		if hook.Namespace == "" {
			hook.Namespace = releaseNamespace
		}
		collectHookLogs(hook, kubeContext)
	}
}

// discoverTestHooks reads the release's hooks via `helm get hooks`.
func discoverTestHooks(release, kubeContext, releaseNamespace string) ([]testHook, error) {
	args := []string{"get", "hooks", release}
	if kubeContext != "" {
		args = append(args, "--kube-context", kubeContext)
	}
	if releaseNamespace != "" {
		args = append(args, "--namespace", releaseNamespace)
	}
	out, err := tscCommandOutputFn("helm", args...)
	if err != nil {
		return nil, fmt.Errorf("helm get hooks %s: %w", release, err)
	}
	return parseTestHooks(out)
}

// parseTestHooks parses the multi-document YAML printed by `helm get hooks`
// and returns the test hooks, stably ordered by hook weight.
func parseTestHooks(data []byte) ([]testHook, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var hooks []testHook
	for {
		var m hookManifest
		err := dec.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parsing helm hooks: %w", err)
		}
		if m.Metadata.Name == "" || !isTestHook(m.Metadata.Annotations[helmHookAnnotation]) {
			continue
		}
		hooks = append(hooks, testHook{
			Kind:      m.Kind,
			Name:      m.Metadata.Name,
			Namespace: m.Metadata.Namespace,
			Weight:    hookWeight(m.Metadata.Annotations[helmHookWeightAnnotation]),
		})
	}
	sort.SliceStable(hooks, func(i, j int) bool { return hooks[i].Weight < hooks[j].Weight })
	return hooks, nil
}

// isTestHook reports whether a comma-separated helm.sh/hook value names a
// test hook.
func isTestHook(annotation string) bool {
	for _, event := range strings.Split(annotation, ",") {
		switch strings.TrimSpace(event) {
		case helmHookTest, helmHookTestSuccess:
			return true
		}
	}
	return false
}

// hookWeight parses a helm.sh/hook-weight value, defaulting to 0.
func hookWeight(annotation string) int {
	weight, err := strconv.Atoi(strings.TrimSpace(annotation))
	if err != nil {
		return 0
	}
	return weight
}

// filterHooks applies helm test's --filter semantics: name=X keeps only the
// named hooks (when any such filter is present) and !name=X drops them.
func filterHooks(hooks []testHook, filters []string) []testHook {
	include, exclude := parseHookFilters(filters)
	var kept []testHook
	for _, hook := range hooks {
		if len(include) > 0 && !include[hook.Name] {
			continue
		}
		if exclude[hook.Name] {
			continue
		}
		kept = append(kept, hook)
	}
	return kept
}

// parseHookFilters splits filter values (which may arrive comma-joined) into
// include and exclude name sets.
func parseHookFilters(filters []string) (include, exclude map[string]bool) {
	include, exclude = map[string]bool{}, map[string]bool{}
	for _, filter := range filters {
		for _, part := range strings.Split(filter, ",") {
			key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			switch key {
			case helmFilterName:
				include[value] = true
			case helmFilterNotName:
				exclude[value] = true
			}
		}
	}
	return include, exclude
}

// collectHookLogs prints the logs of every pod belonging to hook.
func collectHookLogs(hook testHook, kubeContext string) {
	pods, err := podsForHook(hook, kubeContext)
	if err != nil {
		cmdlog.Printf("warning: could not collect logs for test hook %s: %v\n", hook, err)
		return
	}
	for _, pod := range pods {
		cmdlog.Printf(podLogsHeader, pod)
		if err := streamPodLogs(pod, hook.Namespace, kubeContext); err != nil {
			cmdlog.Printf("warning: could not collect logs for pod %s of test hook %s: %v\n", pod, hook, err)
		}
	}
}

// podsForHook returns the pods created by hook: the hook itself for a Pod,
// every pod labelled with the job name for a Job, and none for other kinds.
func podsForHook(hook testHook, kubeContext string) ([]string, error) {
	switch hook.Kind {
	case hookKindPod:
		return []string{hook.Name}, nil
	case hookKindJob:
		return jobPods(hook, kubeContext)
	default:
		return nil, nil
	}
}

// jobPods lists the pods of a Job hook via the job-name label the Job
// controller sets on every pod, including every index of an indexed Job.
func jobPods(hook testHook, kubeContext string) ([]string, error) {
	args := []string{"get", "pods", "-l", jobNameLabel + "=" + hook.Name, "-o", podNamesJSONPath}
	args = appendKubectlTarget(args, hook.Namespace, kubeContext)
	out, err := tscCommandOutputFn("kubectl", args...)
	if err != nil {
		return nil, fmt.Errorf("listing pods: %w", err)
	}
	pods := strings.Fields(string(out))
	if len(pods) == 0 {
		return nil, errNoJobPods
	}
	sort.Strings(pods)
	return pods, nil
}

// streamPodLogs streams every container's logs of pod through the task runner
// so they land where the helm test output lands.
func streamPodLogs(pod, namespace, kubeContext string) error {
	args := appendKubectlTarget([]string{"logs", pod, "--all-containers"}, namespace, kubeContext)
	return deps.TaskRunner.RunCmd("kubectl logs "+pod, tscExecCommand("kubectl", args...))
}

// appendKubectlTarget adds --context and -n when set. With no namespace the
// kube-context's default applies, which is what `helm test` itself used.
func appendKubectlTarget(args []string, namespace, kubeContext string) []string {
	if kubeContext != "" {
		args = append(args, "--context", kubeContext)
	}
	if namespace != "" {
		args = append(args, "-n", namespace)
	}
	return args
}
