package s3sync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// rawS3Client gives a test full control over the raw SDK outputs, which the
// higher-level mockS3Client deliberately hides (pagination tokens, per-object
// delete errors, nil ETags).
type rawS3Client struct {
	head   func(in *s3.HeadObjectInput) (*s3.HeadObjectOutput, error)
	put    func(in *s3.PutObjectInput) (*s3.PutObjectOutput, error)
	list   func(in *s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error)
	delete func(in *s3.DeleteObjectsInput) (*s3.DeleteObjectsOutput, error)
}

func (c *rawS3Client) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if c.head == nil {
		return nil, errors.New("not found")
	}
	return c.head(in)
}

func (c *rawS3Client) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if c.put == nil {
		return &s3.PutObjectOutput{}, nil
	}
	return c.put(in)
}

func (c *rawS3Client) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if c.list == nil {
		return &s3.ListObjectsV2Output{}, nil
	}
	return c.list(in)
}

func (c *rawS3Client) DeleteObjects(_ context.Context, in *s3.DeleteObjectsInput, _ ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error) {
	if c.delete == nil {
		return &s3.DeleteObjectsOutput{}, nil
	}
	return c.delete(in)
}

func TestValidateOptions(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("seeding file: %v", err)
	}

	tests := []struct {
		name    string
		opts    SyncOptions
		wantErr string
	}{
		{name: "valid options", opts: SyncOptions{Bucket: "b", SourceDir: dir}},
		{name: "empty bucket", opts: SyncOptions{SourceDir: dir}, wantErr: "bucket must not be empty"},
		{
			name:    "missing source directory",
			opts:    SyncOptions{Bucket: "b", SourceDir: filepath.Join(dir, "absent")},
			wantErr: "source directory",
		},
		{
			name:    "source path is a file",
			opts:    SyncOptions{Bucket: "b", SourceDir: file},
			wantErr: "is not a directory",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateOptions(tt.opts)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestSync_ClientFactoryFailure(t *testing.T) {
	factoryErr := errors.New("no credentials")
	orig := newS3ClientFn
	t.Cleanup(func() { newS3ClientFn = orig })
	newS3ClientFn = func(context.Context, string, Credentials) (S3API, error) {
		return nil, factoryErr
	}

	got, err := Sync(context.Background(), SyncOptions{Bucket: "b", SourceDir: t.TempDir()})
	if err == nil {
		t.Fatalf("expected an error, got result %+v", got)
	}
	if !errors.Is(err, factoryErr) {
		t.Errorf("error = %v, want it to wrap %v", err, factoryErr)
	}
}

func TestCollectLocalFiles_WalkError(t *testing.T) {
	got, err := collectLocalFiles(filepath.Join(t.TempDir(), "absent"), nil)
	if err == nil {
		t.Fatalf("expected a walk error, got files %v", got)
	}
}

func TestFileMD5_Failures(t *testing.T) {
	dir := t.TempDir()

	tests := []struct {
		name string
		path string
	}{
		{name: "file does not exist", path: filepath.Join(dir, "absent")},
		{name: "path is a directory", path: dir},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fileMD5(tt.path)
			if err == nil {
				t.Fatalf("expected an error, got digest %q", got)
			}
		})
	}
}

func TestSyncOneFile_Failures(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present.txt")
	if err := os.WriteFile(present, []byte("hello"), 0o644); err != nil {
		t.Fatalf("seeding file: %v", err)
	}
	putErr := errors.New("put rejected")

	tests := []struct {
		name    string
		path    string
		client  S3API
		wantErr string
	}{
		{
			name:    "local digest cannot be computed",
			path:    filepath.Join(dir, "absent.txt"),
			client:  &rawS3Client{},
			wantErr: "no such file",
		},
		{
			name:    "upload fails",
			path:    present,
			client:  &rawS3Client{put: func(*s3.PutObjectInput) (*s3.PutObjectOutput, error) { return nil, putErr }},
			wantErr: putErr.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &SyncResult{}

			err := syncOneFile(context.Background(), tt.client, "bucket", "key", tt.path, result)
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestUploadFile_UnreadableSource(t *testing.T) {
	err := uploadFile(context.Background(), &rawS3Client{}, "bucket", "key", filepath.Join(t.TempDir(), "absent"))
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func TestSyncLocalFiles_CollectsPerFileErrors(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.txt")
	if err := os.WriteFile(good, []byte("hello"), 0o644); err != nil {
		t.Fatalf("seeding file: %v", err)
	}

	result := &SyncResult{}
	syncLocalFiles(context.Background(), &rawS3Client{}, SyncOptions{Bucket: "b", TargetPrefix: "p/"}, map[string]string{
		"good.txt": good,
		"gone.txt": filepath.Join(dir, "gone.txt"),
	}, result)

	if len(result.Errors) != 1 {
		t.Fatalf("errors = %v, want exactly one", result.Errors)
	}
	if !strings.Contains(result.Errors[0].Error(), "syncing p/gone.txt") {
		t.Errorf("error = %q, want it to name the failing key", result.Errors[0])
	}
	if result.Uploaded != 1 {
		t.Errorf("uploaded = %d, want 1", result.Uploaded)
	}
}

func TestHeadETag(t *testing.T) {
	tests := []struct {
		name       string
		head       func(*s3.HeadObjectInput) (*s3.HeadObjectOutput, error)
		wantETag   string
		wantExists bool
	}{
		{
			name: "quoted etag is unquoted",
			head: func(*s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
				return &s3.HeadObjectOutput{ETag: aws.String(`"abc123"`)}, nil
			},
			wantETag:   "abc123",
			wantExists: true,
		},
		{
			name: "object exists without an etag",
			head: func(*s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
				return &s3.HeadObjectOutput{}, nil
			},
			wantExists: true,
		},
		{
			name: "head fails",
			head: func(*s3.HeadObjectInput) (*s3.HeadObjectOutput, error) {
				return nil, errors.New("not found")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			etag, exists := headETag(context.Background(), &rawS3Client{head: tt.head}, "bucket", "key")

			if etag != tt.wantETag {
				t.Errorf("etag = %q, want %q", etag, tt.wantETag)
			}
			if exists != tt.wantExists {
				t.Errorf("exists = %v, want %v", exists, tt.wantExists)
			}
		})
	}
}

func TestListRemoteKeys_Paginates(t *testing.T) {
	var seenTokens []string
	client := &rawS3Client{list: func(in *s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error) {
		seenTokens = append(seenTokens, aws.ToString(in.ContinuationToken))
		if in.ContinuationToken == nil {
			return &s3.ListObjectsV2Output{
				Contents:              []types.Object{{Key: aws.String("p/one")}, {Key: nil}},
				IsTruncated:           aws.Bool(true),
				NextContinuationToken: aws.String("page-2"),
			}, nil
		}
		return &s3.ListObjectsV2Output{
			Contents:    []types.Object{{Key: aws.String("p/two")}},
			IsTruncated: aws.Bool(false),
		}, nil
	}}

	keys, err := listRemoteKeys(context.Background(), client, "bucket", "p/")
	if err != nil {
		t.Fatalf("listRemoteKeys returned error: %v", err)
	}
	if strings.Join(keys, ",") != "p/one,p/two" {
		t.Errorf("keys = %v, want [p/one p/two]", keys)
	}
	if strings.Join(seenTokens, ",") != ",page-2" {
		t.Errorf("continuation tokens = %v, want the second page to be requested", seenTokens)
	}
}

func TestListRemoteKeys_Error(t *testing.T) {
	listErr := errors.New("access denied")
	client := &rawS3Client{list: func(*s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error) {
		return nil, listErr
	}}

	got, err := listRemoteKeys(context.Background(), client, "bucket", "p/")
	if err == nil {
		t.Fatalf("expected an error, got keys %v", got)
	}
	if !errors.Is(err, listErr) {
		t.Errorf("error = %v, want it to wrap %v", err, listErr)
	}
}

func TestDeleteKeys(t *testing.T) {
	deleteErr := errors.New("delete rejected")

	tests := []struct {
		name        string
		delete      func(*s3.DeleteObjectsInput) (*s3.DeleteObjectsOutput, error)
		wantDeleted int
		wantErr     bool
	}{
		{name: "all keys deleted", wantDeleted: 2},
		{
			name: "per-object errors reduce the count",
			delete: func(*s3.DeleteObjectsInput) (*s3.DeleteObjectsOutput, error) {
				return &s3.DeleteObjectsOutput{Errors: []types.Error{{Key: aws.String("p/one")}}}, nil
			},
			wantDeleted: 1,
		},
		{
			name: "request failure",
			delete: func(*s3.DeleteObjectsInput) (*s3.DeleteObjectsOutput, error) {
				return nil, deleteErr
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := deleteKeys(context.Background(), &rawS3Client{delete: tt.delete}, "bucket", []string{"p/one", "p/two"})

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if !errors.Is(err, deleteErr) {
					t.Errorf("error = %v, want it to wrap %v", err, deleteErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.wantDeleted {
				t.Errorf("deleted = %d, want %d", got, tt.wantDeleted)
			}
		})
	}
}

func TestDeleteOrphanObjects(t *testing.T) {
	listErr := errors.New("access denied")
	deleteErr := errors.New("delete rejected")

	tests := []struct {
		name        string
		client      *rawS3Client
		local       map[string]string
		wantDeleted int
		wantErr     string
	}{
		{
			name:   "listing fails",
			client: &rawS3Client{list: func(*s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error) { return nil, listErr }},
			// The error is recorded rather than returned, so the sync can report
			// everything else it managed to do.
			wantErr: "listing remote objects",
		},
		{
			name: "nothing is orphaned",
			client: &rawS3Client{
				list: func(*s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error) {
					return &s3.ListObjectsV2Output{Contents: []types.Object{{Key: aws.String("p/one")}}}, nil
				},
				delete: func(*s3.DeleteObjectsInput) (*s3.DeleteObjectsOutput, error) {
					return nil, fmt.Errorf("DeleteObjects must not be called")
				},
			},
			local: map[string]string{"one": "/tmp/one"},
		},
		{
			name: "orphans are deleted",
			client: &rawS3Client{list: func(*s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error) {
				return &s3.ListObjectsV2Output{Contents: []types.Object{{Key: aws.String("p/gone")}}}, nil
			}},
			wantDeleted: 1,
		},
		{
			name: "delete failure is recorded",
			client: &rawS3Client{
				list: func(*s3.ListObjectsV2Input) (*s3.ListObjectsV2Output, error) {
					return &s3.ListObjectsV2Output{Contents: []types.Object{{Key: aws.String("p/gone")}}}, nil
				},
				delete: func(*s3.DeleteObjectsInput) (*s3.DeleteObjectsOutput, error) { return nil, deleteErr },
			},
			wantErr: "deleting objects",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &SyncResult{}
			opts := SyncOptions{Bucket: "bucket", TargetPrefix: "p/", Delete: true}

			deleteOrphanObjects(context.Background(), tt.client, opts, tt.local, result)

			if result.Deleted != tt.wantDeleted {
				t.Errorf("deleted = %d, want %d", result.Deleted, tt.wantDeleted)
			}
			if tt.wantErr == "" {
				if len(result.Errors) != 0 {
					t.Fatalf("errors = %v, want none", result.Errors)
				}
				return
			}
			if len(result.Errors) != 1 {
				t.Fatalf("errors = %v, want exactly one", result.Errors)
			}
			if !strings.Contains(result.Errors[0].Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", result.Errors[0], tt.wantErr)
			}
		})
	}
}

// captureS3SyncStderr redirects os.Stderr for the duration of fn.
func captureS3SyncStderr(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating pipe: %v", err)
	}
	orig := os.Stderr
	os.Stderr = w

	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		_, _ = io.Copy(&b, r)
		done <- b.String()
	}()

	fn()

	os.Stderr = orig
	if err := w.Close(); err != nil {
		t.Fatalf("closing pipe: %v", err)
	}
	out := <-done
	if err := r.Close(); err != nil {
		t.Fatalf("closing pipe reader: %v", err)
	}
	return out
}
