package deploy

import (
	"context"
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/s3sync"

	"github.com/spf13/cobra"
)

// s3-assets command-specific flags
var s3AccessKey string
var s3SecretKey string

// s3-assets source and destination flags
var s3SourceDir string
var s3TargetPrefix string
var s3Bucket string
var s3Region string
var s3Excludes []string
var s3Delete bool

// Package-level function variables for s3sync, enabling test substitution.
var s3syncSync = s3sync.Sync
var s3syncDiscoverBucket = s3sync.DiscoverBucket
var s3syncDiscoverRegion = s3sync.DiscoverRegion

// defaultS3Excludes are always applied when syncing to a cluster.
var defaultS3Excludes = []string{"*.dist-info/*", ".lock", "__pycache__/*"}

func newS3AssetsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "s3-assets",
		Short: "Sync S3 assets to a cluster",
		Long: `Sync a local directory to the AWS S3 bucket of a target cluster.

  gol deploy s3-assets --cluster my-cluster \
    --source-dir artifacts/s3-staging/content-core/ \
    --target-prefix airflow-dags/content-core/

The bucket name is auto-discovered from the s3-config ConfigMap on the cluster,
or can be provided via --bucket. The region is likewise taken from that
ConfigMap when --region and the cluster config leave it unset.

Credentials are resolved in this order:
  1. --s3-access-key / --s3-secret-key
  2. config.yaml (clusters.<name>.s3.access-key / .secret-key)
  3. the AWS default credential chain (SSO, environment variables)

The access key and secret key must be supplied together; supplying only one is
rejected rather than silently ignored.

Default exclude patterns: *.dist-info/*, .lock, __pycache__/*
Use --exclude to add additional patterns.

The --delete flag (default: true) removes S3 objects not present locally,
matching 'aws s3 sync --delete' behaviour.`,
		RunE: cmdlog.WrapRunE("deploy", nil, func(cmd *cobra.Command, args []string) error {
			return executeDeployS3Assets()
		}),
	}

	cmd.Flags().StringVar(&s3SourceDir, "source-dir", "", "Local directory to sync to S3 (required)")
	cmd.Flags().StringVar(&s3TargetPrefix, "target-prefix", "", "S3 key prefix for uploaded files (required)")
	cmd.Flags().StringVar(&s3Bucket, "bucket", "", "S3 bucket name (auto-discovered from ConfigMap if not set)")
	cmd.Flags().StringVar(&s3Region, "region", "", "AWS region (auto-detected if not set)")
	cmd.Flags().StringSliceVar(&s3Excludes, "exclude", nil, "File patterns to exclude from sync (repeatable)")
	cmd.Flags().BoolVar(&s3Delete, "delete", true, "Remove S3 objects not present locally (default: true)")
	cmd.Flags().StringVar(&s3AccessKey, "s3-access-key", "", "S3 access key (overrides cluster config)")
	cmd.Flags().StringVar(&s3SecretKey, "s3-secret-key", "", "S3 secret key (overrides cluster config)")

	return cmd
}

func executeDeployS3Assets() error {
	clusterCfg, err := configGetCluster(cluster)
	if err != nil {
		return fmt.Errorf("cluster configuration error: %w", err)
	}
	return executeGenericS3Assets(clusterCfg)
}

func executeGenericS3Assets(clusterCfg *config.ClusterConfig) error {
	if err := validateGenericFlags(); err != nil {
		return err
	}

	bucket, err := resolveGenericBucket(clusterCfg)
	if err != nil {
		return err
	}

	region := resolveGenericRegion(clusterCfg)
	creds, err := resolveGenericCredentials(clusterCfg)
	if err != nil {
		return err
	}
	excludes := mergeExcludes(defaultS3Excludes, s3Excludes)

	opts := s3sync.SyncOptions{
		SourceDir:    s3SourceDir,
		Bucket:       bucket,
		TargetPrefix: s3TargetPrefix,
		Region:       region,
		AccessKey:    creds.AccessKey,
		SecretKey:    creds.SecretKey,
		SessionToken: creds.SessionToken,
		Excludes:     excludes,
		Delete:       s3Delete,
	}

	cmdlog.Printf("Syncing %q to s3://%s/%s\n", s3SourceDir, bucket, s3TargetPrefix)

	result, err := s3syncSync(context.Background(), opts)
	if err != nil {
		return fmt.Errorf("s3 sync failed: %w", err)
	}

	cmdlog.Printf("S3 sync complete: %d uploaded, %d updated, %d unchanged, %d deleted\n",
		result.Uploaded, result.Updated, result.Unchanged, result.Deleted)

	if len(result.Errors) > 0 {
		for _, e := range result.Errors {
			cmdlog.Printf("  error: %v\n", e)
		}
		return fmt.Errorf("s3 sync completed with %d error(s)", len(result.Errors))
	}
	return nil
}

// resolveGenericRegion determines the AWS region using the priority:
// --region flag → cluster config → the s3-config ConfigMap on the cluster.
// An empty result leaves region detection to the AWS default chain.
func resolveGenericRegion(clusterCfg *config.ClusterConfig) string {
	return resolveDeployS3Region(firstNonEmpty(s3Region, clusterCfg.S3.Region), clusterCfg.KubeContext, s3syncDiscoverRegion)
}

// credentialSource is one tier of the S3 credential precedence chain, paired
// with the hint shown when that tier is the one at fault.
type credentialSource struct {
	creds s3sync.Credentials
	hint  string
}

// selectCredentialPair applies precedence at the *pair* level: the first tier
// that supplies either half wins outright, and lower tiers are not consulted.
//
// Resolving each field independently would let a --s3-access-key flag pair up
// with a secret key from cluster config. That combination is not something any
// user asked for: it authenticates as neither identity, and it fails at the S3
// call with a signature error that points at no particular tier. Failing on
// the half-supplied tier instead keeps the reported problem where the user can
// actually fix it.
func selectCredentialPair(fallbackHint string, sources ...credentialSource) (s3sync.Credentials, string) {
	for _, src := range sources {
		if src.creds.AccessKey != "" || src.creds.SecretKey != "" {
			return src.creds, src.hint
		}
	}
	return s3sync.Credentials{}, fallbackHint
}

// flagCredentialHint and configCredentialHint name the specific tier that is
// half-configured, so the error tells the user which one to complete.
const (
	flagCredentialHint   = "supply both --s3-access-key and --s3-secret-key"
	configCredentialHint = "set both clusters.<name>.s3.access-key and .secret-key"
	anyCredentialHint    = "supply --s3-access-key/--s3-secret-key or configure clusters.<name>.s3.access-key/.secret-key"
)

// resolveGenericCredentials determines S3 credentials from flags,
// then cluster configuration, then the AWS default credential chain.
// Precedence applies to the pair, not to each key — see selectCredentialPair.
func resolveGenericCredentials(clusterCfg *config.ClusterConfig) (s3sync.Credentials, error) {
	creds, hint := selectCredentialPair(anyCredentialHint,
		credentialSource{
			creds: s3sync.Credentials{AccessKey: s3AccessKey, SecretKey: s3SecretKey},
			hint:  flagCredentialHint,
		},
		credentialSource{
			creds: s3sync.Credentials{AccessKey: clusterCfg.S3.AccessKey, SecretKey: clusterCfg.S3.SecretKey},
			hint:  configCredentialHint,
		},
	)
	if err := validateCredentialPair(creds, hint); err != nil {
		return s3sync.Credentials{}, err
	}
	return creds, nil
}

// resolveDeployS3Region resolves a deploy S3 region from explicit config first,
// then the cluster's s3-config ConfigMap. An empty result intentionally leaves
// region selection to the AWS default chain.
func resolveDeployS3Region(configuredRegion, kubeContext string, discoverFn func(string) string) string {
	if configuredRegion != "" {
		return configuredRegion
	}
	return discoverFn(kubeContext)
}

// validateCredentialPair rejects a half-supplied access/secret key pair, which
// would otherwise be dropped silently by the S3 client. The hint names the
// mechanism the calling command actually reads, so the remediation is always
// actionable.
func validateCredentialPair(creds s3sync.Credentials, fallbackHint string) error {
	if creds.AccessKey != "" && creds.SecretKey == "" {
		return fmt.Errorf("an S3 access key was supplied without a secret key — %s, or neither to use the AWS default credential chain", fallbackHint)
	}
	if creds.SecretKey != "" && creds.AccessKey == "" {
		return fmt.Errorf("an S3 secret key was supplied without an access key — %s, or neither to use the AWS default credential chain", fallbackHint)
	}
	return nil
}

// validateGenericFlags checks that the required flags are set.
func validateGenericFlags() error {
	if s3SourceDir == "" {
		return fmt.Errorf("--source-dir is required")
	}
	if s3TargetPrefix == "" {
		return fmt.Errorf("--target-prefix is required")
	}
	return nil
}

// resolveGenericBucket determines the S3 bucket using the priority:
// --bucket flag → cluster config S3.Bucket → DiscoverBucket(kube-context).
func resolveGenericBucket(clusterCfg *config.ClusterConfig) (string, error) {
	if s3Bucket != "" {
		return s3Bucket, nil
	}
	if clusterCfg.S3.Bucket != "" {
		return clusterCfg.S3.Bucket, nil
	}
	bucket, err := s3syncDiscoverBucket(clusterCfg.KubeContext)
	if err != nil {
		return "", fmt.Errorf("bucket discovery failed: %w", err)
	}
	return bucket, nil
}

// mergeExcludes combines default exclude patterns with user-provided ones,
// avoiding duplicates.
func mergeExcludes(defaults, extras []string) []string {
	seen := make(map[string]bool, len(defaults))
	merged := make([]string, 0, len(defaults)+len(extras))
	for _, p := range defaults {
		seen[p] = true
		merged = append(merged, p)
	}
	for _, p := range extras {
		if !seen[p] {
			merged = append(merged, p)
		}
	}
	return merged
}

// firstNonEmpty returns the first non-empty string from the provided values.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
