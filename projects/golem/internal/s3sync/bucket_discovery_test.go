package s3sync

import (
	"fmt"
	"strings"
	"testing"
)

// stubExecCommand replaces execCommandFn for the duration of a test.
func stubExecCommand(t *testing.T, fn func(string, ...string) (string, error)) {
	t.Helper()
	orig := execCommandFn
	execCommandFn = fn
	t.Cleanup(func() { execCommandFn = orig })
}

func TestDiscoverBucket(t *testing.T) {
	tests := []struct {
		name       string
		stubOutput string
		stubErr    error
		wantBucket string
		wantErrSub string
	}{
		{
			name:       "happy path returns bucket name",
			stubOutput: "my-s3-bucket",
			wantBucket: "my-s3-bucket",
		},
		{
			name:       "kubectl error",
			stubErr:    fmt.Errorf("connection refused"),
			wantErrSub: "discovering S3 bucket",
		},
		{
			name:       "empty output",
			stubOutput: "",
			wantErrSub: "S3_BUCKET is empty",
		},
		{
			name:       "trims whitespace",
			stubOutput: "  trimmed-bucket  ",
			wantBucket: "trimmed-bucket",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubExecCommand(t, func(_ string, _ ...string) (string, error) {
				if tt.stubErr != nil {
					return "", tt.stubErr
				}
				return strings.TrimSpace(tt.stubOutput), nil
			})

			bucket, err := DiscoverBucket("test-context")
			if tt.wantErrSub != "" {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Errorf("error %q should contain %q", err, tt.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if bucket != tt.wantBucket {
				t.Errorf("bucket = %q, want %q", bucket, tt.wantBucket)
			}
		})
	}
}

func TestExecCommand(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantOutput string
		wantErrSub string
	}{
		{
			name:       "success trims trailing newline",
			args:       []string{"-c", "printf 'ok\\n'"},
			wantOutput: "ok",
		},
		{
			name:       "failure includes stderr",
			args:       []string{"-c", "echo boom >&2; exit 1"},
			wantErrSub: "boom",
		},
		{
			name:       "failure with empty stderr still errors",
			args:       []string{"-c", "exit 1"},
			wantErrSub: "exit status",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := execCommand("sh", tt.args...)
			if tt.wantErrSub != "" {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Errorf("error %q should contain %q", err, tt.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out != tt.wantOutput {
				t.Errorf("output = %q, want %q", out, tt.wantOutput)
			}
		})
	}
}

func TestDiscoverRegion(t *testing.T) {
	const kubeContext = "test-context"
	tests := []struct {
		name       string
		stubOutput string
		stubErr    error
		wantRegion string
	}{
		{
			name:       "happy path returns region",
			stubOutput: "us-west-2",
			wantRegion: "us-west-2",
		},
		{
			name:    "kubectl error returns empty",
			stubErr: fmt.Errorf("connection refused"),
		},
		{
			name:       "empty output returns empty",
			stubOutput: "",
		},
		{
			name:       "trims whitespace",
			stubOutput: "  us-east-1\n",
			wantRegion: "us-east-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotName string
			var gotArgs []string
			stubExecCommand(t, func(name string, args ...string) (string, error) {
				gotName = name
				gotArgs = append([]string(nil), args...)
				if tt.stubErr != nil {
					return "", tt.stubErr
				}
				return tt.stubOutput, nil
			})

			region := DiscoverRegion(kubeContext)
			if region != tt.wantRegion {
				t.Errorf("region = %q, want %q", region, tt.wantRegion)
			}
			assertDiscoverRegionInvocation(t, gotName, gotArgs, kubeContext)
		})
	}
}

func assertDiscoverRegionInvocation(t *testing.T, name string, args []string, kubeContext string) {
	t.Helper()
	if name != "kubectl" {
		t.Errorf("command = %q, want kubectl", name)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--context "+kubeContext) {
		t.Errorf("kubectl args %q should include --context %s", joined, kubeContext)
	}
	if !strings.Contains(joined, "jsonpath={.data.AWS_REGION}") {
		t.Errorf("kubectl args %q should request AWS_REGION jsonpath", joined)
	}
}
