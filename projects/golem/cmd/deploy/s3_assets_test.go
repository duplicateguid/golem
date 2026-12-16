package deploy

import (
	"context"
	"fmt"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/s3sync"
)

func TestS3AssetsCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	sub := findSubcommand(cmd, "s3-assets")
	if sub == nil {
		t.Fatal("s3-assets sub-command should exist")
	}
}

func TestS3AssetsCmd_HasShortDescription(t *testing.T) {
	cmd := newS3AssetsCmd()
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
}

func TestS3AssetsCmd_HasS3Flags(t *testing.T) {
	cmd := newS3AssetsCmd()
	for _, name := range []string{"s3-access-key", "s3-secret-key"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("should have a --%s flag", name)
		}
	}
	for _, name := range []string{"bundle", "s3-endpoint-url"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("--%s should not exist", name)
		}
	}
}

func TestS3AssetsCmd_HasGenericFlags(t *testing.T) {
	cmd := newS3AssetsCmd()
	for _, name := range []string{"source-dir", "target-prefix", "bucket", "region", "exclude", "delete"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("should have a --%s flag", name)
		}
	}
}

func TestDeployS3Assets_ClusterConfigError(t *testing.T) {
	defer stubGuard(&configGetCluster, func(name string) (*config.ClusterConfig, error) {
		return nil, fmt.Errorf("no such cluster")
	})()

	defer stubGuard(&cluster, "nonexistent")()

	err := executeDeployS3Assets()
	if err == nil {
		t.Fatal("expected cluster config error")
	}
	if !contains(err.Error(), "cluster configuration") {
		t.Errorf("expected cluster config error, got: %v", err)
	}
}

// --- Sync behaviour tests ---

type regionDiscoveryCapture struct {
	called      bool
	kubeContext string
}

func stubS3DiscoverRegion(t *testing.T, region string) *regionDiscoveryCapture {
	t.Helper()
	capture := &regionDiscoveryCapture{}
	t.Cleanup(stubGuard(&s3syncDiscoverRegion, func(kubeContext string) string {
		capture.called = true
		capture.kubeContext = kubeContext
		return region
	}))
	return capture
}

// genericStubs sets common stubs for generic cluster tests and returns a
// cleanup function. The capturedOpts pointer receives the SyncOptions passed
// to s3syncSync.
func genericStubs(t *testing.T, clusterCfg *config.ClusterConfig, capturedOpts *s3sync.SyncOptions) func() {
	t.Helper()
	c1 := stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return clusterCfg, nil
	})
	c2 := stubGuard(&s3syncSync, func(_ context.Context, opts s3sync.SyncOptions) (*s3sync.SyncResult, error) {
		*capturedOpts = opts
		return &s3sync.SyncResult{Uploaded: 2, Updated: 1}, nil
	})
	c3 := stubGuard(&s3syncDiscoverBucket, func(kubeCtx string) (string, error) {
		return "discovered-bucket", nil
	})
	c4 := stubGuard(&s3syncDiscoverRegion, func(string) string {
		return "discovered-region"
	})
	t.Cleanup(c4)
	c5 := stubGuard(&cluster, "generic")
	// Reset generic flags to safe defaults
	c6 := stubGuard(&s3SourceDir, t.TempDir())
	c7 := stubGuard(&s3TargetPrefix, "dags/core/")
	c8 := stubGuard(&s3Bucket, "")
	c9 := stubGuard(&s3Region, "")
	c11 := stubGuard(&s3Excludes, []string(nil))
	c12 := stubGuard(&s3Delete, true)
	c15 := stubGuard(&s3AccessKey, "")
	c16 := stubGuard(&s3SecretKey, "")

	return func() {
		c16()
		c15()
		c12()
		c11()
		c9()
		c8()
		c7()
		c6()
		c5()
		c4()
		c3()
		c2()
		c1()
	}
}

func TestDeployS3Assets_GenericCluster_HappyPath(t *testing.T) {
	var captured s3sync.SyncOptions
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
	}, &captured)
	defer cleanup()

	err := executeDeployS3Assets()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if captured.Bucket != "discovered-bucket" {
		t.Errorf("expected discovered bucket, got %q", captured.Bucket)
	}
	if captured.TargetPrefix != "dags/core/" {
		t.Errorf("expected target prefix 'dags/core/', got %q", captured.TargetPrefix)
	}
	if captured.SourceDir == "" {
		t.Error("expected source dir to be set")
	}
	if !captured.Delete {
		t.Error("expected delete=true by default")
	}
	// Verify default excludes are present
	for _, pattern := range defaultS3Excludes {
		found := false
		for _, e := range captured.Excludes {
			if e == pattern {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected default exclude %q in excludes %v", pattern, captured.Excludes)
		}
	}
}

func TestDeployS3Assets_GenericCluster_BucketFromConfig(t *testing.T) {
	var captured s3sync.SyncOptions
	discoverCalled := false
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
		S3:          config.ClusterS3Config{Bucket: "config-bucket"},
	}, &captured)
	defer cleanup()

	defer stubGuard(&s3syncDiscoverBucket, func(string) (string, error) {
		discoverCalled = true
		return "discovered", nil
	})()

	err := executeDeployS3Assets()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.Bucket != "config-bucket" {
		t.Errorf("expected config bucket, got %q", captured.Bucket)
	}
	if discoverCalled {
		t.Error("DiscoverBucket should not be called when config has a bucket")
	}
}

func TestDeployS3Assets_GenericCluster_BucketFromFlag(t *testing.T) {
	var captured s3sync.SyncOptions
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
		S3:          config.ClusterS3Config{Bucket: "config-bucket"},
	}, &captured)
	defer cleanup()

	defer stubGuard(&s3Bucket, "flag-bucket")()

	err := executeDeployS3Assets()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.Bucket != "flag-bucket" {
		t.Errorf("expected flag bucket, got %q", captured.Bucket)
	}
}

func TestDeployS3Assets_GenericCluster_MissingSourceDir(t *testing.T) {
	var captured s3sync.SyncOptions
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
	}, &captured)
	defer cleanup()

	defer stubGuard(&s3SourceDir, "")()

	err := executeDeployS3Assets()
	if err == nil {
		t.Fatal("expected error for missing --source-dir")
	}
	if !contains(err.Error(), "--source-dir") {
		t.Errorf("expected --source-dir error, got: %v", err)
	}
}

func TestDeployS3Assets_GenericCluster_MissingTargetPrefix(t *testing.T) {
	var captured s3sync.SyncOptions
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
	}, &captured)
	defer cleanup()

	defer stubGuard(&s3TargetPrefix, "")()

	err := executeDeployS3Assets()
	if err == nil {
		t.Fatal("expected error for missing --target-prefix")
	}
	if !contains(err.Error(), "--target-prefix") {
		t.Errorf("expected --target-prefix error, got: %v", err)
	}
}

func TestDeployS3Assets_GenericCluster_DefaultExcludes(t *testing.T) {
	var captured s3sync.SyncOptions
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
	}, &captured)
	defer cleanup()

	defer stubGuard(&s3Excludes, []string{"*.tmp", ".lock"})()

	err := executeDeployS3Assets()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// All defaults must be present
	for _, pattern := range defaultS3Excludes {
		found := false
		for _, e := range captured.Excludes {
			if e == pattern {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected default exclude %q in %v", pattern, captured.Excludes)
		}
	}
	// User extra "*.tmp" must also be present
	found := false
	for _, e := range captured.Excludes {
		if e == "*.tmp" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected user exclude '*.tmp' in %v", captured.Excludes)
	}
	// Duplicate ".lock" should not appear twice
	count := 0
	for _, e := range captured.Excludes {
		if e == ".lock" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("expected '.lock' once, found %d times in %v", count, captured.Excludes)
	}
}

func TestDeployS3Assets_GenericCluster_RegionFallback(t *testing.T) {
	var captured s3sync.SyncOptions
	cleanup := genericStubs(t, &config.ClusterConfig{
		KubeContext: "hub-ctx",
		S3:          config.ClusterS3Config{Bucket: "b", Region: "us-west-2"},
	}, &captured)
	defer cleanup()

	err := executeDeployS3Assets()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.Region != "us-west-2" {
		t.Errorf("expected region 'us-west-2', got %q", captured.Region)
	}
}

func TestResolveGenericRegion(t *testing.T) {
	tests := []struct {
		name               string
		flagRegion         string
		configRegion       string
		discoveredRegion   string
		wantRegion         string
		wantDiscoverCalled bool
	}{
		{
			name:             "flag wins over cluster config",
			flagRegion:       "us-east-2",
			configRegion:     "us-west-2",
			discoveredRegion: "us-west-1",
			wantRegion:       "us-east-2",
		},
		{
			name:             "cluster config wins over discovery",
			configRegion:     "us-west-2",
			discoveredRegion: "us-west-1",
			wantRegion:       "us-west-2",
		},
		{
			name:               "discovery used when flag and config are empty",
			discoveredRegion:   "us-west-1",
			wantRegion:         "us-west-1",
			wantDiscoverCalled: true,
		},
		{
			name:               "empty discovery result passes through",
			wantDiscoverCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&s3Region, tt.flagRegion)()
			capture := stubS3DiscoverRegion(t, tt.discoveredRegion)
			got := resolveGenericRegion(&config.ClusterConfig{
				KubeContext: "tenant-context",
				S3:          config.ClusterS3Config{Region: tt.configRegion},
			})

			if got != tt.wantRegion {
				t.Errorf("region = %q, want %q", got, tt.wantRegion)
			}
			if capture.called != tt.wantDiscoverCalled {
				t.Errorf("discover called = %t, want %t", capture.called, tt.wantDiscoverCalled)
			}
			if capture.called && capture.kubeContext != "tenant-context" {
				t.Errorf("discover kube context = %q, want %q", capture.kubeContext, "tenant-context")
			}
		})
	}
}

// credentialPrecedenceCase describes one credential-resolution scenario for
// a sync.
type credentialPrecedenceCase struct {
	name                   string
	flagAccessKey          string
	flagSecretKey          string
	configAccessKey        string
	configSecretKey        string
	wantAccessKey          string
	wantSecretKey          string
	wantSyncCalled         bool
	wantError              bool
	wantActionableSnippets []string
}

func TestDeployS3Assets_GenericCluster_CredentialPrecedence(t *testing.T) {
	tests := []credentialPrecedenceCase{
		{
			name:           "flags take precedence",
			flagAccessKey:  "flag-access",
			flagSecretKey:  "flag-secret",
			wantAccessKey:  "flag-access",
			wantSecretKey:  "flag-secret",
			wantSyncCalled: true,
		},
		{
			name:            "cluster config credentials take precedence",
			configAccessKey: "config-access",
			configSecretKey: "config-secret",
			wantAccessKey:   "config-access",
			wantSecretKey:   "config-secret",
			wantSyncCalled:  true,
		},
		{
			name:           "default credential chain is used when no static credentials exist",
			wantSyncCalled: true,
		},
		{
			name:                   "partial explicit credentials are rejected",
			flagAccessKey:          "only-access",
			wantSyncCalled:         false,
			wantError:              true,
			wantActionableSnippets: []string{"--s3-secret-key"},
		},
		{
			name:                   "partial secret key without access key is rejected",
			flagSecretKey:          "only-secret",
			wantSyncCalled:         false,
			wantError:              true,
			wantActionableSnippets: []string{"--s3-access-key"},
		},
		{
			// Precedence is per pair, not per key: a flag access key must not
			// be completed from cluster config. That hybrid authenticates as
			// neither identity and fails at the S3 call with a signature error
			// that implicates no particular tier.
			name:                   "flag access key is not completed from config",
			flagAccessKey:          "flag-access",
			configAccessKey:        "config-access",
			configSecretKey:        "config-secret",
			wantSyncCalled:         false,
			wantError:              true,
			wantActionableSnippets: []string{"--s3-secret-key"},
		},
		{
			name:                   "flag secret key is not completed from config",
			flagSecretKey:          "flag-secret",
			configAccessKey:        "config-access",
			configSecretKey:        "config-secret",
			wantSyncCalled:         false,
			wantError:              true,
			wantActionableSnippets: []string{"--s3-access-key"},
		},
		{
			// A complete flag pair still wins over a complete config pair.
			name:            "complete flag pair wins over complete config pair",
			flagAccessKey:   "flag-access",
			flagSecretKey:   "flag-secret",
			configAccessKey: "config-access",
			configSecretKey: "config-secret",
			wantAccessKey:   "flag-access",
			wantSecretKey:   "flag-secret",
			wantSyncCalled:  true,
		},
		{
			// A half-configured config tier must name the config keys, not the
			// flags — the user has to fix it where they set it.
			name:                   "half-configured config tier names the config keys",
			configAccessKey:        "config-access",
			wantSyncCalled:         false,
			wantError:              true,
			wantActionableSnippets: []string{"clusters.<name>.s3.access-key"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured s3sync.SyncOptions
			syncCalled := false
			cleanup := genericStubs(t, &config.ClusterConfig{
				KubeContext: "hub-ctx",
				S3: config.ClusterS3Config{
					Bucket:    "tenant-bucket",
					AccessKey: tt.configAccessKey,
					SecretKey: tt.configSecretKey,
				},
			}, &captured)
			defer cleanup()
			defer stubGuard(&s3AccessKey, tt.flagAccessKey)()
			defer stubGuard(&s3SecretKey, tt.flagSecretKey)()
			defer stubGuard(&s3syncSync, func(_ context.Context, opts s3sync.SyncOptions) (*s3sync.SyncResult, error) {
				syncCalled = true
				captured = opts
				return &s3sync.SyncResult{}, nil
			})()
			err := executeGenericS3Assets(&config.ClusterConfig{
				KubeContext: "hub-ctx",
				S3: config.ClusterS3Config{
					Bucket:    "tenant-bucket",
					AccessKey: tt.configAccessKey,
					SecretKey: tt.configSecretKey,
				},
			})
			assertCredentialCase(t, tt, credentialCaseResult{
				err:        err,
				captured:   captured,
				syncCalled: syncCalled,
			})
		})
	}
}

// credentialCaseResult captures what executeGenericS3Assets did for one case.
type credentialCaseResult struct {
	err        error
	captured   s3sync.SyncOptions
	syncCalled bool
}

func assertCredentialCase(t *testing.T, want credentialPrecedenceCase, got credentialCaseResult) {
	t.Helper()
	if want.wantError {
		if got.err == nil {
			t.Fatal("expected error")
		}
		for _, snippet := range want.wantActionableSnippets {
			if !contains(got.err.Error(), snippet) {
				t.Errorf("expected error %q to contain %q", got.err.Error(), snippet)
			}
		}
	} else if got.err != nil {
		t.Fatalf("unexpected error: %v", got.err)
	}
	if got.syncCalled != want.wantSyncCalled {
		t.Errorf("sync called = %t, want %t", got.syncCalled, want.wantSyncCalled)
	}
	if got.captured.AccessKey != want.wantAccessKey {
		t.Errorf("access key = %q, want %q", got.captured.AccessKey, want.wantAccessKey)
	}
	if got.captured.SecretKey != want.wantSecretKey {
		t.Errorf("secret key = %q, want %q", got.captured.SecretKey, want.wantSecretKey)
	}
}

func TestDeployS3Assets_GenericCluster_SyncError(t *testing.T) {
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{
			KubeContext: "hub-ctx",
			S3:          config.ClusterS3Config{Bucket: "b"},
		}, nil
	})()
	defer stubGuard(&s3syncSync, func(_ context.Context, _ s3sync.SyncOptions) (*s3sync.SyncResult, error) {
		return nil, fmt.Errorf("access denied")
	})()
	stubS3DiscoverRegion(t, "discovered-region")
	defer stubGuard(&cluster, "generic")()
	defer stubGuard(&s3SourceDir, t.TempDir())()
	defer stubGuard(&s3TargetPrefix, "prefix/")()
	defer stubGuard(&s3Bucket, "")()
	defer stubGuard(&s3Region, "")()
	defer stubGuard(&s3Excludes, []string(nil))()
	defer stubGuard(&s3Delete, true)()
	defer stubGuard(&s3AccessKey, "")()
	defer stubGuard(&s3SecretKey, "")()

	err := executeDeployS3Assets()
	if err == nil {
		t.Fatal("expected sync error")
	}
	if !contains(err.Error(), "access denied") {
		t.Errorf("expected 'access denied' in error, got: %v", err)
	}
}

func TestDeployS3Assets_GenericCluster_PartialErrors(t *testing.T) {
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{
			KubeContext: "hub-ctx",
			S3:          config.ClusterS3Config{Bucket: "b"},
		}, nil
	})()
	defer stubGuard(&s3syncSync, func(_ context.Context, _ s3sync.SyncOptions) (*s3sync.SyncResult, error) {
		return &s3sync.SyncResult{
			Uploaded: 1,
			Errors:   []error{fmt.Errorf("upload failed: access denied for key foo.py")},
		}, nil
	})()
	stubS3DiscoverRegion(t, "discovered-region")
	defer stubGuard(&cluster, "generic")()
	defer stubGuard(&s3SourceDir, t.TempDir())()
	defer stubGuard(&s3TargetPrefix, "prefix/")()
	defer stubGuard(&s3Bucket, "")()
	defer stubGuard(&s3Region, "")()
	defer stubGuard(&s3Excludes, []string(nil))()
	defer stubGuard(&s3Delete, true)()
	defer stubGuard(&s3AccessKey, "")()
	defer stubGuard(&s3SecretKey, "")()

	err := executeDeployS3Assets()
	if err == nil {
		t.Fatal("expected error when result contains per-file errors")
	}
	if !contains(err.Error(), "error(s)") {
		t.Errorf("expected error count in message, got: %v", err)
	}
}

func TestDeployS3Assets_GenericCluster_DiscoverBucketError(t *testing.T) {
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{
			KubeContext: "hub-ctx",
		}, nil
	})()
	defer stubGuard(&s3syncDiscoverBucket, func(string) (string, error) {
		return "", fmt.Errorf("kubectl not found")
	})()
	stubS3DiscoverRegion(t, "discovered-region")
	defer stubGuard(&cluster, "generic")()
	defer stubGuard(&s3SourceDir, t.TempDir())()
	defer stubGuard(&s3TargetPrefix, "prefix/")()
	defer stubGuard(&s3Bucket, "")()
	defer stubGuard(&s3Region, "")()
	defer stubGuard(&s3Excludes, []string(nil))()
	defer stubGuard(&s3Delete, true)()

	err := executeDeployS3Assets()
	if err == nil {
		t.Fatal("expected bucket discovery error")
	}
	if !contains(err.Error(), "bucket discovery") {
		t.Errorf("expected bucket discovery error, got: %v", err)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := firstNonEmpty("", "", "c"); got != "c" {
		t.Errorf("expected 'c', got %q", got)
	}
	if got := firstNonEmpty("a", "b"); got != "a" {
		t.Errorf("expected 'a', got %q", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestMergeExcludes(t *testing.T) {
	tests := []struct {
		name     string
		defaults []string
		extras   []string
		wantLen  int
	}{
		{"no extras", []string{"a", "b"}, nil, 2},
		{"with extras", []string{"a"}, []string{"b", "c"}, 3},
		{"deduplicates", []string{"a", "b"}, []string{"a", "c"}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeExcludes(tt.defaults, tt.extras)
			if len(got) != tt.wantLen {
				t.Errorf("mergeExcludes() returned %d items, want %d: %v", len(got), tt.wantLen, got)
			}
		})
	}
}
