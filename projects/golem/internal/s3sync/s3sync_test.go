package s3sync

import (
	"context"
	"crypto/md5" //nolint:gosec // MD5 is used only for ETag comparison, not security
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ---------------------------------------------------------------------------
// Mock S3 client
// ---------------------------------------------------------------------------

type mockS3Client struct {
	// headObjectFn is called for HeadObject; nil means "not found".
	headObjectFn func(key string) (*s3.HeadObjectOutput, error)
	// putObjectFn records uploads.
	putObjectFn func(key string) error
	// listObjectsV2Fn returns a slice of object keys.
	listObjectsV2Fn func(prefix string) ([]string, error)
	// deleteObjectsFn records deletions.
	deleteObjectsFn func(keys []string) error
}

func (m *mockS3Client) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if m.headObjectFn == nil {
		return nil, fmt.Errorf("not found")
	}
	return m.headObjectFn(*in.Key)
}

func (m *mockS3Client) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if m.putObjectFn != nil {
		if err := m.putObjectFn(*in.Key); err != nil {
			return nil, err
		}
	}
	return &s3.PutObjectOutput{}, nil
}

func (m *mockS3Client) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if m.listObjectsV2Fn == nil {
		return &s3.ListObjectsV2Output{}, nil
	}
	keys, err := m.listObjectsV2Fn(*in.Prefix)
	if err != nil {
		return nil, err
	}
	contents := make([]types.Object, len(keys))
	for i, k := range keys {
		k := k
		contents[i] = types.Object{Key: &k}
	}
	return &s3.ListObjectsV2Output{Contents: contents}, nil
}

func (m *mockS3Client) DeleteObjects(_ context.Context, in *s3.DeleteObjectsInput, _ ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error) {
	var keys []string
	for _, obj := range in.Delete.Objects {
		keys = append(keys, *obj.Key)
	}
	if m.deleteObjectsFn != nil {
		if err := m.deleteObjectsFn(keys); err != nil {
			return nil, err
		}
	}
	return &s3.DeleteObjectsOutput{}, nil
}

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

// stubNewS3Client replaces newS3ClientFn for the duration of a test.
func stubNewS3Client(t *testing.T, client S3API) {
	t.Helper()
	orig := newS3ClientFn
	newS3ClientFn = func(_ context.Context, _ string, _ Credentials) (S3API, error) {
		return client, nil
	}
	t.Cleanup(func() { newS3ClientFn = orig })
}

// writeTempFile creates a file with the given content under dir.
func writeTempFile(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// md5Hex is a test helper that computes the MD5 hex string.
func md5Hex(content string) string {
	sum := md5.Sum([]byte(content)) //nolint:gosec // MD5 for ETag comparison only
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------------
// Sync tests
// ---------------------------------------------------------------------------

func TestSync(t *testing.T) {
	tests := []struct {
		name        string
		setupDir    func(t *testing.T, dir string)
		opts        func(dir string) SyncOptions
		mock        func(uploaded *[]string) *mockS3Client
		wantUp      int
		wantUpdate  int
		wantUnch    int
		wantDel     int
		wantErrSync bool
	}{
		{
			name: "happy path uploads new files",
			setupDir: func(t *testing.T, dir string) {
				t.Helper()
				writeTempFile(t, dir, "a.txt", "hello")
				writeTempFile(t, dir, "sub/b.txt", "world")
			},
			opts: func(dir string) SyncOptions {
				return SyncOptions{
					SourceDir:    dir,
					Bucket:       "my-bucket",
					TargetPrefix: "prefix/",
				}
			},
			mock: func(uploaded *[]string) *mockS3Client {
				return &mockS3Client{
					putObjectFn: func(key string) error {
						*uploaded = append(*uploaded, key)
						return nil
					},
				}
			},
			wantUp: 2,
		},
		{
			name: "skips unchanged files matching ETag",
			setupDir: func(t *testing.T, dir string) {
				t.Helper()
				writeTempFile(t, dir, "same.txt", "data")
			},
			opts: func(dir string) SyncOptions {
				return SyncOptions{
					SourceDir:    dir,
					Bucket:       "b",
					TargetPrefix: "p/",
				}
			},
			mock: func(_ *[]string) *mockS3Client {
				etag := md5Hex("data")
				return &mockS3Client{
					headObjectFn: func(_ string) (*s3.HeadObjectOutput, error) {
						return &s3.HeadObjectOutput{ETag: &etag}, nil
					},
				}
			},
			wantUnch: 1,
		},
		{
			name: "updates changed files",
			setupDir: func(t *testing.T, dir string) {
				t.Helper()
				writeTempFile(t, dir, "changed.txt", "new-data")
			},
			opts: func(dir string) SyncOptions {
				return SyncOptions{
					SourceDir:    dir,
					Bucket:       "b",
					TargetPrefix: "p/",
				}
			},
			mock: func(uploaded *[]string) *mockS3Client {
				oldETag := "old-etag-does-not-match"
				return &mockS3Client{
					headObjectFn: func(_ string) (*s3.HeadObjectOutput, error) {
						return &s3.HeadObjectOutput{ETag: &oldETag}, nil
					},
					putObjectFn: func(key string) error {
						*uploaded = append(*uploaded, key)
						return nil
					},
				}
			},
			wantUpdate: 1,
		},
		{
			name: "delete mode removes orphan objects",
			setupDir: func(t *testing.T, dir string) {
				t.Helper()
				writeTempFile(t, dir, "keep.txt", "keep")
			},
			opts: func(dir string) SyncOptions {
				return SyncOptions{
					SourceDir:    dir,
					Bucket:       "b",
					TargetPrefix: "p/",
					Delete:       true,
				}
			},
			mock: func(uploaded *[]string) *mockS3Client {
				return &mockS3Client{
					putObjectFn: func(key string) error {
						*uploaded = append(*uploaded, key)
						return nil
					},
					listObjectsV2Fn: func(_ string) ([]string, error) {
						return []string{"p/keep.txt", "p/orphan.txt"}, nil
					},
				}
			},
			wantUp:  1,
			wantDel: 1,
		},
		{
			name: "exclude patterns filter files",
			setupDir: func(t *testing.T, dir string) {
				t.Helper()
				writeTempFile(t, dir, "good.py", "code")
				writeTempFile(t, dir, "skip.pyc", "bytecode")
			},
			opts: func(dir string) SyncOptions {
				return SyncOptions{
					SourceDir:    dir,
					Bucket:       "b",
					TargetPrefix: "p/",
					Excludes:     []string{"*.pyc"},
				}
			},
			mock: func(uploaded *[]string) *mockS3Client {
				return &mockS3Client{
					putObjectFn: func(key string) error {
						*uploaded = append(*uploaded, key)
						return nil
					},
				}
			},
			wantUp: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.setupDir(t, dir)
			var uploaded []string
			mock := tt.mock(&uploaded)
			stubNewS3Client(t, mock)

			opts := tt.opts(dir)
			result, err := Sync(context.Background(), opts)
			if tt.wantErrSync {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.Uploaded != tt.wantUp {
				t.Errorf("Uploaded = %d, want %d", result.Uploaded, tt.wantUp)
			}
			if result.Updated != tt.wantUpdate {
				t.Errorf("Updated = %d, want %d", result.Updated, tt.wantUpdate)
			}
			if result.Unchanged != tt.wantUnch {
				t.Errorf("Unchanged = %d, want %d", result.Unchanged, tt.wantUnch)
			}
			if result.Deleted != tt.wantDel {
				t.Errorf("Deleted = %d, want %d", result.Deleted, tt.wantDel)
			}
		})
	}
}

func TestSyncPassesSessionTokenToClientFactory(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "asset.txt", "content")

	var got Credentials
	orig := newS3ClientFn
	newS3ClientFn = func(_ context.Context, _ string, creds Credentials) (S3API, error) {
		got = creds
		return &mockS3Client{}, nil
	}
	t.Cleanup(func() { newS3ClientFn = orig })

	_, err := Sync(context.Background(), SyncOptions{
		SourceDir:    dir,
		Bucket:       "bucket",
		AccessKey:    "access-key",
		SecretKey:    "secret-key",
		SessionToken: "session-token",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := Credentials{
		AccessKey:    "access-key",
		SecretKey:    "secret-key",
		SessionToken: "session-token",
	}
	if got != want {
		t.Errorf("credentials = %#v, want %#v", got, want)
	}
}

func TestNewS3ClientCredentials(t *testing.T) {
	tests := []struct {
		name      string
		creds     Credentials
		envAccess string
		envSecret string
		envToken  string
		want      Credentials
	}{
		{
			name: "static credentials include session token",
			creds: Credentials{
				AccessKey:    "ak",
				SecretKey:    "sk",
				SessionToken: "st",
			},
			envAccess: "env-ak",
			envSecret: "env-sk",
			envToken:  "env-st",
			want: Credentials{
				AccessKey:    "ak",
				SecretKey:    "sk",
				SessionToken: "st",
			},
		},
		{
			name:      "region only uses default credential chain",
			envAccess: "env-ak",
			envSecret: "env-sk",
			envToken:  "env-st",
			want: Credentials{
				AccessKey:    "env-ak",
				SecretKey:    "env-sk",
				SessionToken: "env-st",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateAWSConfig(t)
			t.Setenv("AWS_ACCESS_KEY_ID", tt.envAccess)
			t.Setenv("AWS_SECRET_ACCESS_KEY", tt.envSecret)
			t.Setenv("AWS_SESSION_TOKEN", tt.envToken)

			got := realS3ClientCredentials(t, tt.creds)
			if got != tt.want {
				t.Errorf("resolved credentials = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func isolateAWSConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	// An SSO-based dev shell almost always exports AWS_PROFILE, and the isolated
	// config file above does not define it, so shared-config resolution would
	// fail before the assertion under test ever ran.
	t.Setenv("AWS_PROFILE", "")
}

func realS3ClientCredentials(t *testing.T, creds Credentials) Credentials {
	t.Helper()
	ctx := context.Background()
	client, err := newS3Client(ctx, "us-east-1", creds)
	if err != nil {
		t.Fatalf("newS3Client() error: %v", err)
	}
	realClient, ok := client.(*s3.Client)
	if !ok {
		t.Fatalf("newS3Client() = %T, want *s3.Client", client)
	}
	resolved, err := realClient.Options().Credentials.Retrieve(ctx)
	if err != nil {
		t.Fatalf("retrieving credentials from S3 client: %v", err)
	}
	return Credentials{
		AccessKey:    resolved.AccessKeyID,
		SecretKey:    resolved.SecretAccessKey,
		SessionToken: resolved.SessionToken,
	}
}

func TestSync_EmptyBucket(t *testing.T) {
	dir := t.TempDir()
	_, err := Sync(context.Background(), SyncOptions{
		SourceDir: dir,
		Bucket:    "",
	})
	if err == nil {
		t.Fatal("expected error for empty bucket, got nil")
	}
	if !strings.Contains(err.Error(), "bucket must not be empty") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSync_MissingSourceDir(t *testing.T) {
	_, err := Sync(context.Background(), SyncOptions{
		SourceDir: "/nonexistent/dir/xyz",
		Bucket:    "b",
	})
	if err == nil {
		t.Fatal("expected error for missing source dir, got nil")
	}
	if !strings.Contains(err.Error(), "source directory") {
		t.Errorf("unexpected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Exclude pattern tests
// ---------------------------------------------------------------------------

func TestIsExcluded(t *testing.T) {
	tests := []struct {
		name     string
		relPath  string
		excludes []string
		want     bool
	}{
		{
			name:     "no excludes",
			relPath:  "foo.txt",
			excludes: nil,
			want:     false,
		},
		{
			name:     "match by extension",
			relPath:  "foo.pyc",
			excludes: []string{"*.pyc"},
			want:     true,
		},
		{
			name:     "no match",
			relPath:  "foo.py",
			excludes: []string{"*.pyc"},
			want:     false,
		},
		{
			name:     "match base name from nested path",
			relPath:  "sub/dir/foo.pyc",
			excludes: []string{"*.pyc"},
			want:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isExcluded(tt.relPath, tt.excludes)
			if got != tt.want {
				t.Errorf("isExcluded(%q, %v) = %v, want %v", tt.relPath, tt.excludes, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Key computation tests
// ---------------------------------------------------------------------------

func TestKeyComputation(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		rel    string
		want   string
	}{
		{
			name:   "basic prefix",
			prefix: "dags/core/",
			rel:    "my_dag.py",
			want:   "dags/core/my_dag.py",
		},
		{
			name:   "nested relative path",
			prefix: "dags/core/",
			rel:    "sub/dir/file.txt",
			want:   "dags/core/sub/dir/file.txt",
		},
		{
			name:   "empty prefix",
			prefix: "",
			rel:    "file.txt",
			want:   "file.txt",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizePrefix(tt.prefix) + tt.rel
			if got != tt.want {
				t.Errorf("key = %q, want %q", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// normalizePrefix tests
// ---------------------------------------------------------------------------

func TestNormalizePrefix(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", ""},
		{"prefix/", "prefix/"},
		{"prefix", "prefix/"},
		{"a/b/c", "a/b/c/"},
		{"a/b/c/", "a/b/c/"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := normalizePrefix(tt.input)
			if got != tt.want {
				t.Errorf("normalizePrefix(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
