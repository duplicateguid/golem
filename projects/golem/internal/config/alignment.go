package config

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
	"github.com/spf13/viper"
)

// currentKubeContextFn runs `kubectl config current-context`. Package-level
// variable so tests can replace it.
var currentKubeContextFn = currentKubeContext

// AlignmentState classifies how a cluster's configured kube-context relates to
// the kubectl current-context.
type AlignmentState int

const (
	// AlignmentAligned means kubectl's current-context is the cluster's kube-context.
	AlignmentAligned AlignmentState = iota
	// AlignmentDrifted means kubectl's current-context is a different context.
	AlignmentDrifted
	// AlignmentUnknown means the current-context could not be determined
	// (kubectl missing, or no current-context set).
	AlignmentUnknown
	// AlignmentNotApplicable means the cluster has no kube-context to compare.
	AlignmentNotApplicable
)

// String returns the stable lowercase, hyphenated name used in --json output.
func (s AlignmentState) String() string {
	switch s {
	case AlignmentAligned:
		return "aligned"
	case AlignmentDrifted:
		return "drifted"
	case AlignmentUnknown:
		return "unknown"
	case AlignmentNotApplicable:
		return "not-applicable"
	default:
		return "unknown"
	}
}

// Alignment is the result of comparing a cluster's kube-context with the
// kubectl current-context. Raw kubectl/helm key off current-context while
// golem keys off active-cluster, so the two can silently drift apart.
type Alignment struct {
	Cluster         string
	ExpectedContext string
	CurrentContext  string
	State           AlignmentState
	// Remedy is set only when State is AlignmentDrifted.
	Remedy string
}

// CheckKubeContextAlignment compares the kube-context configured for
// clusterName with kubectl's current-context. An error is returned only when
// the cluster is not defined in config or its config entry cannot be parsed;
// an undeterminable current-context is reported as
// AlignmentUnknown so callers can decide whether to fail closed.
func CheckKubeContextAlignment(clusterName string) (Alignment, error) {
	key := fmt.Sprintf(fmtClusterKey, clusterName)
	if !viper.IsSet(key) {
		return Alignment{}, fmt.Errorf("cluster %q is not defined in config", clusterName)
	}
	var cfg ClusterConfig
	if err := viper.UnmarshalKey(key, &cfg); err != nil {
		return Alignment{}, fmt.Errorf("parsing cluster %q config: %w", clusterName, err)
	}

	a := Alignment{Cluster: clusterName, ExpectedContext: cfg.KubeContext}
	if cfg.KubeContext == "" {
		a.State = AlignmentNotApplicable
		return a, nil
	}

	current, err := currentKubeContextFn()
	if err != nil || current == "" {
		a.State = AlignmentUnknown
		return a, nil
	}
	a.CurrentContext = current

	if current == cfg.KubeContext {
		a.State = AlignmentAligned
		return a, nil
	}
	a.State = AlignmentDrifted
	a.Remedy = driftRemedy(clusterName, cfg.KubeContext)
	return a, nil
}

// shellSafe matches values that need no quoting in a POSIX shell word.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9@._:/=+-]+$`)

// shellQuote returns s as a single POSIX shell word, single-quoting it only
// when it contains characters outside the safe set.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// quotedArg renders s as a command argument: quoted when needed, and preceded
// by `--` when it could be read as a flag, so a leading '-' is never parsed as
// an option by cobra or kubectl. Common names stay plain.
func quotedArg(s string) string {
	if strings.HasPrefix(s, "-") {
		return "-- " + shellQuote(s)
	}
	return shellQuote(s)
}

// driftRemedy builds the copy-pasteable remedy for a drifted cluster.
func driftRemedy(cluster, kubeContext string) string {
	return fmt.Sprintf("run: gol cluster switch %s (or: kubectl config use-context %s)",
		quotedArg(cluster), quotedArg(kubeContext))
}

func currentKubeContext() (string, error) {
	out, err := exec.Command("kubectl", "config", "current-context").Output()
	if err != nil {
		return "", fmt.Errorf("kubectl config current-context: %w", toolexec.Explain(toolexec.Kubectl, err))
	}
	return strings.TrimSpace(string(out)), nil
}
