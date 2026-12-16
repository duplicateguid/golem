package s3sync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNewS3Client_ConfigLoadFailure covers the LoadDefaultConfig error branch by
// pointing the AWS SDK at a malformed shared-config file and selecting a profile
// inside it, which makes config resolution fail deterministically and offline.
func TestNewS3Client_ConfigLoadFailure(t *testing.T) {
	dir := t.TempDir()
	badConfig := filepath.Join(dir, "config")
	if err := os.WriteFile(badConfig, []byte("[profile broken\nkey = ["), 0o644); err != nil {
		t.Fatalf("seeding malformed config: %v", err)
	}
	t.Setenv("AWS_CONFIG_FILE", badConfig)
	t.Setenv("AWS_PROFILE", "broken")

	client, err := newS3Client(context.Background(), "us-east-1", Credentials{})
	if err == nil {
		t.Fatalf("newS3Client() expected an error, got client %v", client)
	}
	if !strings.Contains(err.Error(), "loading AWS config") {
		t.Errorf("error = %q, want it to mention loading AWS config", err)
	}
}
