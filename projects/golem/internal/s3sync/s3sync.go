// Package s3sync provides native AWS S3 directory synchronisation.
// It walks a local directory, compares files with remote S3 objects by
// ETag (MD5), and uploads only new or changed files.  Optionally it
// deletes remote objects that no longer exist locally.
package s3sync

import (
	"context"
	"crypto/md5" //nolint:gosec // MD5 is used only for ETag comparison, not security
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3API is the subset of the S3 client used by this package.
// It is satisfied by *s3.Client and can be replaced in tests.
type S3API interface {
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	DeleteObjects(ctx context.Context, params *s3.DeleteObjectsInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error)
	HeadObject(ctx context.Context, params *s3.HeadObjectInput, optFns ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
}

// Credentials holds a static AWS credential triple. SessionToken is required
// for temporary credentials issued by STS and must be empty for long-lived
// IAM user keys.
type Credentials struct {
	AccessKey    string
	SecretKey    string
	SessionToken string
}

// newS3ClientFn is the factory used to create an S3 client.
// Tests replace this with a stub via stubNewS3Client.
var newS3ClientFn = newS3Client

func newS3Client(ctx context.Context, region string, creds Credentials) (S3API, error) {
	opts := []func(*awsconfig.LoadOptions) error{}
	if region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	if creds.AccessKey != "" && creds.SecretKey != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(creds.AccessKey, creds.SecretKey, creds.SessionToken),
		))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = true
	}), nil
}

// SyncOptions configures a directory-to-S3 sync operation.
type SyncOptions struct {
	SourceDir    string   // Local directory to sync
	Bucket       string   // S3 bucket name
	TargetPrefix string   // S3 key prefix (e.g. "airflow-dags/content-core/")
	Region       string   // AWS region (empty = auto-detect from AWS config)
	AccessKey    string   // AWS access key ID (empty = use default credential chain)
	SecretKey    string   // AWS secret access key (empty = use default credential chain)
	SessionToken string   // AWS session token (required for temporary STS credentials)
	Excludes     []string // Glob patterns to exclude (e.g. "*.dist-info/*")
	Delete       bool     // Remove S3 objects not present locally
}

// SyncResult contains the outcome of a Sync operation.
type SyncResult struct {
	Uploaded  int
	Updated   int
	Unchanged int
	Deleted   int
	Errors    []error
}

// Sync synchronises SourceDir to s3://Bucket/TargetPrefix.
func Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
	if err := validateOptions(opts); err != nil {
		return nil, err
	}
	opts.TargetPrefix = normalizePrefix(opts.TargetPrefix)

	client, err := newS3ClientFn(ctx, opts.Region, Credentials{
		AccessKey:    opts.AccessKey,
		SecretKey:    opts.SecretKey,
		SessionToken: opts.SessionToken,
	})
	if err != nil {
		return nil, err
	}

	localFiles, err := collectLocalFiles(opts.SourceDir, opts.Excludes)
	if err != nil {
		return nil, err
	}

	result := &SyncResult{}
	syncLocalFiles(ctx, client, opts, localFiles, result)

	if opts.Delete {
		deleteOrphanObjects(ctx, client, opts, localFiles, result)
	}
	return result, nil
}

// validateOptions performs basic validation on SyncOptions.
func validateOptions(opts SyncOptions) error {
	if opts.Bucket == "" {
		return fmt.Errorf("bucket must not be empty")
	}
	info, err := os.Stat(opts.SourceDir)
	if err != nil {
		return fmt.Errorf("source directory %q: %w", opts.SourceDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source path %q is not a directory", opts.SourceDir)
	}
	return nil
}

// normalizePrefix ensures the prefix ends with "/" when non-empty.
func normalizePrefix(prefix string) string {
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		return prefix + "/"
	}
	return prefix
}

// collectLocalFiles walks SourceDir and returns a map of S3-key-style
// relative paths to their absolute local path, honouring exclude patterns.
func collectLocalFiles(sourceDir string, excludes []string) (map[string]string, error) {
	files := make(map[string]string)
	err := filepath.WalkDir(sourceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		// Convert to forward slashes for S3 keys.
		rel = filepath.ToSlash(rel)
		if isExcluded(rel, excludes) {
			return nil
		}
		files[rel] = path
		return nil
	})
	return files, err
}

// isExcluded reports whether relPath matches any of the exclude patterns.
func isExcluded(relPath string, excludes []string) bool {
	for _, pattern := range excludes {
		if matched, _ := filepath.Match(pattern, relPath); matched {
			return true
		}
		// Also try matching just the base name for simple patterns.
		if matched, _ := filepath.Match(pattern, filepath.Base(relPath)); matched {
			return true
		}
	}
	return false
}

// syncLocalFiles uploads new or changed files to S3.
func syncLocalFiles(ctx context.Context, client S3API, opts SyncOptions, localFiles map[string]string, result *SyncResult) {
	for rel, absPath := range localFiles {
		key := opts.TargetPrefix + rel
		err := syncOneFile(ctx, client, opts.Bucket, key, absPath, result)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Errorf("syncing %s: %w", key, err))
		}
	}
}

// syncOneFile compares a single local file with the remote object and
// uploads it when necessary.
func syncOneFile(ctx context.Context, client S3API, bucket, key, absPath string, result *SyncResult) error {
	localMD5, err := fileMD5(absPath)
	if err != nil {
		return err
	}

	remoteETag, exists := headETag(ctx, client, bucket, key)
	if exists && remoteETag == localMD5 {
		result.Unchanged++
		return nil
	}

	if err := uploadFile(ctx, client, bucket, key, absPath); err != nil {
		return err
	}

	if exists {
		result.Updated++
	} else {
		result.Uploaded++
	}
	return nil
}

// headETag returns the ETag (without quotes) and whether the object exists.
func headETag(ctx context.Context, client S3API, bucket, key string) (string, bool) {
	out, err := client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &bucket,
		Key:    &key,
	})
	if err != nil {
		return "", false
	}
	if out.ETag == nil {
		return "", true
	}
	return strings.Trim(*out.ETag, "\""), true
}

// fileMD5 returns the hex-encoded MD5 digest of a file.
func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := md5.New() //nolint:gosec // MD5 for ETag comparison only
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// uploadFile puts a local file into S3 and prints progress to stdout.
func uploadFile(ctx context.Context, client S3API, bucket, key, absPath string) error {
	f, err := os.Open(absPath)
	if err != nil {
		return err
	}
	defer f.Close()

	_, _ = fmt.Fprintf(os.Stdout, "  uploading: %s\n", key)

	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &bucket,
		Key:    &key,
		Body:   f,
	})
	return err
}

// deleteOrphanObjects removes S3 objects under TargetPrefix that do not
// correspond to any local file.
func deleteOrphanObjects(ctx context.Context, client S3API, opts SyncOptions, localFiles map[string]string, result *SyncResult) {
	remoteKeys, err := listRemoteKeys(ctx, client, opts.Bucket, opts.TargetPrefix)
	if err != nil {
		result.Errors = append(result.Errors, fmt.Errorf("listing remote objects: %w", err))
		return
	}

	toDelete := orphanKeys(remoteKeys, opts.TargetPrefix, localFiles)
	if len(toDelete) == 0 {
		return
	}

	deleted, err := deleteKeys(ctx, client, opts.Bucket, toDelete)
	result.Deleted += deleted
	if err != nil {
		result.Errors = append(result.Errors, err)
	}
}

// listRemoteKeys returns all object keys under the given prefix.
func listRemoteKeys(ctx context.Context, client S3API, bucket, prefix string) ([]string, error) {
	var keys []string
	input := &s3.ListObjectsV2Input{
		Bucket: &bucket,
		Prefix: &prefix,
	}
	for {
		out, err := client.ListObjectsV2(ctx, input)
		if err != nil {
			return nil, err
		}
		for _, obj := range out.Contents {
			if obj.Key != nil {
				keys = append(keys, *obj.Key)
			}
		}
		if out.IsTruncated == nil || !*out.IsTruncated {
			break
		}
		input.ContinuationToken = out.NextContinuationToken
	}
	return keys, nil
}

// orphanKeys returns remote keys that have no corresponding local file.
func orphanKeys(remoteKeys []string, prefix string, localFiles map[string]string) []string {
	var orphans []string
	for _, key := range remoteKeys {
		rel := strings.TrimPrefix(key, prefix)
		if _, ok := localFiles[rel]; !ok {
			orphans = append(orphans, key)
		}
	}
	return orphans
}

// deleteKeys deletes the given keys from the bucket and returns the count.
func deleteKeys(ctx context.Context, client S3API, bucket string, keys []string) (int, error) {
	objects := make([]types.ObjectIdentifier, len(keys))
	for i, k := range keys {
		k := k
		objects[i] = types.ObjectIdentifier{Key: &k}
	}
	out, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: &bucket,
		Delete: &types.Delete{Objects: objects, Quiet: boolPtr(true)},
	})
	if err != nil {
		return 0, fmt.Errorf("deleting objects: %w", err)
	}
	deleted := len(keys)
	if out != nil && len(out.Errors) > 0 {
		deleted -= len(out.Errors)
	}
	return deleted, nil
}

func boolPtr(b bool) *bool { return &b }
