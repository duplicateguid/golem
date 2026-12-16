package s3sync

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// execCommandFn abstracts exec.Command so tests can stub it.
var execCommandFn = execCommand

const kubectlRequestTimeout = "60s"

func execCommand(name string, args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = toolexec.Explain(name, err)
		// Without stderr the caller only ever sees "exit status 1", which is
		// useless when diagnosing a credential or RBAC failure.
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return "", fmt.Errorf("%w: %s", err, detail)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// DiscoverBucket retrieves the S3 bucket name from the s3-config ConfigMap
// in the given Kubernetes context.
func DiscoverBucket(kubeContext string) (string, error) {
	bucket, err := execCommandFn(
		"kubectl", "--context", kubeContext,
		"get", "configmap", "s3-config",
		"-o", "jsonpath={.data.S3_BUCKET}",
	)
	if err != nil {
		return "", fmt.Errorf("discovering S3 bucket from context %q: %w", kubeContext, err)
	}
	if bucket == "" {
		return "", fmt.Errorf("S3_BUCKET is empty in s3-config ConfigMap (context %q)", kubeContext)
	}
	return bucket, nil
}

// DiscoverRegion retrieves the AWS region from the s3-config ConfigMap in the
// given Kubernetes context. An empty string is returned when the region cannot
// be determined, leaving the caller to fall back to the AWS default chain.
//
// The request is bounded: this now runs on the critical path of every generic
// deploy, and an API server that accepts the connection but never answers would
// otherwise hang the deploy indefinitely.
func DiscoverRegion(kubeContext string) string {
	region, err := execCommandFn(
		"kubectl", "--context", kubeContext,
		"--request-timeout="+kubectlRequestTimeout,
		"get", "configmap", "s3-config",
		"-o", "jsonpath={.data.AWS_REGION}",
	)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(region)
}
