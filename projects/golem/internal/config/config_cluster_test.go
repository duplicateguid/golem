package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// setupRemotesConfig is a helper that resets viper, writes
// the given YAML to a temp config dir, and calls InitConfig. It returns the
// path to the config file.
func setupRemotesConfig(t *testing.T, yaml string) string {
	t.Helper()
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()
	return cfgPath
}

// TestReloadAndSecureConfigFile verifies that a config rewritten out of band —
// by `gol config edit` — is re-read and re-hardened, and that a file the
// editor left unparseable is restricted anyway: the broken edit may be exactly
// the one that introduced a secret.
func TestReloadAndSecureConfigFile(t *testing.T) {
	t.Run("hardens a config that gained a secret", func(t *testing.T) {
		resetViper()
		t.Cleanup(resetViper)

		cfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfg, []byte("clusters:\n  orion:\n    password: hunter2\n"), 0644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		viper.SetConfigFile(cfg)

		if err := ReloadAndSecureConfigFile(); err != nil {
			t.Fatalf("ReloadAndSecureConfigFile() error: %v", err)
		}
		info, err := os.Stat(cfg)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("mode = %o, want 0600", got)
		}
	})

	t.Run("restricts an unparseable config before reporting the error", func(t *testing.T) {
		resetViper()
		t.Cleanup(resetViper)

		cfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfg, []byte("clusters:\n  orion:\n   password: \"unterminated\n\t- broken\n"), 0644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		viper.SetConfigFile(cfg)

		err := ReloadAndSecureConfigFile()
		if err == nil {
			t.Fatal("ReloadAndSecureConfigFile() = nil, want a parse error")
		}
		info, statErr := os.Stat(cfg)
		if statErr != nil {
			t.Fatalf("stat: %v", statErr)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("mode = %o, want 0600 — a config the editor broke may still hold a secret", got)
		}
	})

	// The running process can install a whole-map override (`config remote
	// remove` Sets remotes), and an explicit Set outranks the file for the
	// rest of the process. Layering another ReadInConfig on top leaves that
	// stale map in place, so a key the override already carries keeps its old
	// value — a template's empty `password: ""` masks the real password the
	// editor just typed, and the file is left world-readable.
	t.Run("a stale explicit override cannot mask a newly added secret", func(t *testing.T) {
		resetViper()
		t.Cleanup(resetViper)

		cfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfg, []byte("clusters:\n  orion:\n    password: \"\"\n"), 0644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		viper.SetConfigFile(cfg)
		if err := viper.ReadInConfig(); err != nil {
			t.Fatalf("seed read: %v", err)
		}
		// Stand in for an InitConfig step that Sets the whole map.
		viper.Set(keyClusters, viper.GetStringMap(keyClusters))
		if configHasSecrets() {
			t.Fatal("precondition: an empty password must not count as a secret")
		}

		// The editor fills the password in.
		if err := os.WriteFile(cfg, []byte("clusters:\n  orion:\n    password: hunter2\n"), 0644); err != nil {
			t.Fatalf("rewrite config: %v", err)
		}

		if err := ReloadAndSecureConfigFile(); err != nil {
			t.Fatalf("ReloadAndSecureConfigFile() error: %v", err)
		}
		info, err := os.Stat(cfg)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("mode = %o, want 0600 — the stale override masked the new password", got)
		}
	})
}

func TestRequirePushRegistries(t *testing.T) {
	tests := []struct {
		name    string
		cfg     ClusterConfig
		wantErr bool
	}{
		{name: "without registries", cfg: ClusterConfig{KubeContext: "ctx"}, wantErr: true},
		{name: "with registries", cfg: ClusterConfig{KubeContext: "ctx", Registries: []string{"reg.example.com"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := RequirePushRegistries("a", &tt.cfg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RequirePushRegistries() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !strings.Contains(err.Error(), "clusters.a") {
				t.Errorf("error %q does not name the config key to fix", err)
			}
		})
	}
}

func TestClusterNames_ReturnsSortedList(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	content := `clusters:
  staging:
    registries:
      - staging-reg.example.com
    kube-context: staging-ctx
  alpha:
    registries:
      - alpha-reg.example.com
    kube-context: alpha-ctx
  bravo:
    kube-context: bravo-ctx
  charlie:
    registries:
      - charlie-reg.example.com
    kube-context: charlie-ctx
`
	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	names := ClusterNames()
	if len(names) != 4 {
		t.Fatalf("expected 4 cluster names, got %d: %v", len(names), names)
	}
	// Should be sorted alphabetically
	if names[0] != "alpha" || names[1] != "bravo" || names[2] != "charlie" || names[3] != "staging" {
		t.Errorf("ClusterNames() = %v, want [alpha bravo charlie staging]", names)
	}
}

func TestGetCluster_S3BucketAndRegion(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	content := `clusters:
  eks:
    kube-context: eks-ctx
    s3:
      bucket: theatrical-binturong-que3aw
      region: ca-central-1
  eks-full:
    registries:
      - registry.example.com
    kube-context: eks-full-ctx
    s3:
      access-key: AKIAIOSFODNN7EXAMPLE
      secret-key: wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY
      bucket: my-full-bucket
      region: ca-central-1
  legacy:
    registries:
      - registry.example.com
    kube-context: legacy-ctx
    s3:
      access-key: minioaccess
      secret-key: miniosecret
`

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	tests := []struct {
		name     string
		cluster  string
		wantS3   ClusterS3Config
		wantRegs int
		wantCtx  string
	}{
		{
			name:    "cluster with bucket and region only, no registries",
			cluster: "eks",
			wantS3: ClusterS3Config{
				Bucket: "theatrical-binturong-que3aw",
				Region: "ca-central-1",
			},
			wantRegs: 0,
			wantCtx:  "eks-ctx",
		},
		{
			name:    "cluster with all S3 fields",
			cluster: "eks-full",
			wantS3: ClusterS3Config{
				AccessKey: "AKIAIOSFODNN7EXAMPLE",
				SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
				Bucket:    "my-full-bucket",
				Region:    "ca-central-1",
			},
			wantRegs: 1,
			wantCtx:  "eks-full-ctx",
		},
		{
			name:    "legacy MinIO cluster without bucket/region",
			cluster: "legacy",
			wantS3: ClusterS3Config{
				AccessKey: "minioaccess",
				SecretKey: "miniosecret",
			},
			wantRegs: 1,
			wantCtx:  "legacy-ctx",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := GetCluster(tt.cluster)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(cfg.Registries) != tt.wantRegs {
				t.Errorf("got %d registries, want %d", len(cfg.Registries), tt.wantRegs)
			}
			if cfg.KubeContext != tt.wantCtx {
				t.Errorf("KubeContext = %q, want %q", cfg.KubeContext, tt.wantCtx)
			}
			if cfg.S3 != tt.wantS3 {
				t.Errorf("S3 = %+v, want %+v", cfg.S3, tt.wantS3)
			}
		})
	}
}

// legacyClusterConfig holds keys of removed cluster types, some under neutral
// stand-in names, next to a surviving s3 block and an unknown future key. It
// must still load.
const legacyClusterConfig = `active-cluster: legacy
clusters:
  legacy:
    vsphere-nova-cluster: true
    legacy-type-cluster: true
    vm-name: old-vm
    control-plane: cp.example.com
    username: admin
    password: hunter2
    master-ip: 192.0.2.10
    puppet-host: puppet.example.com
    bundle-dir: /var/bundles
    workers: 4
    some-future-key: value
    registries:
      - registry.example.com
    kube-context: legacy-ctx
    s3:
      url: https://s3.example.com
      access-key: AKIAEXAMPLE
      secret-key: secretEXAMPLE
      bucket: legacy-bucket
      region: eu-west-1
  bare:
    kube-context: bare-ctx
`

// TestLegacyClusterKeysStillLoad proves an existing config.yaml that still
// carries keys of removed cluster types loads without error or validation
// warnings, keeps its s3 settings, and is still restricted to 0600 because
// it holds S3 keys.
func TestLegacyClusterKeysStillLoad(t *testing.T) {
	cfgPath := setupRemotesConfig(t, legacyClusterConfig)
	t.Cleanup(resetViper)

	if errs := ValidateConfig(); len(errs) != 0 {
		t.Fatalf("ValidateConfig() = %v, want no errors", errs)
	}

	tests := []struct {
		name    string
		cluster string
		want    ClusterConfig
	}{
		{
			name:    "legacy keys ignored, s3 kept",
			cluster: "legacy",
			want: ClusterConfig{
				Registries:  []string{"registry.example.com"},
				KubeContext: "legacy-ctx",
				S3: ClusterS3Config{
					AccessKey: "AKIAEXAMPLE",
					SecretKey: "secretEXAMPLE",
					Bucket:    "legacy-bucket",
					Region:    "eu-west-1",
				},
			},
		},
		{
			name:    "kube-context only cluster",
			cluster: "bare",
			want:    ClusterConfig{KubeContext: "bare-ctx"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := GetCluster(tt.cluster)
			if err != nil {
				t.Fatalf("GetCluster(%q) error = %v", tt.cluster, err)
			}
			if cfg.KubeContext != tt.want.KubeContext || cfg.S3 != tt.want.S3 ||
				strings.Join(cfg.Registries, ",") != strings.Join(tt.want.Registries, ",") {
				t.Errorf("GetCluster(%q) = %+v, want %+v", tt.cluster, *cfg, tt.want)
			}
		})
	}

	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != secretConfigFileMode {
		t.Errorf("mode = %o, want %o for a config holding S3 keys", got, secretConfigFileMode)
	}
}

// TestS3KeysAloneRestrictConfigFile verifies that S3 keys, with no legacy
// password anywhere, are enough to keep config.yaml at 0600.
func TestS3KeysAloneRestrictConfigFile(t *testing.T) {
	cfgPath := setupRemotesConfig(t, "clusters:\n  c1:\n    kube-context: ctx\n    s3:\n      secret-key: s3cr3t\n")
	t.Cleanup(resetViper)

	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != secretConfigFileMode {
		t.Errorf("mode = %o, want %o", got, secretConfigFileMode)
	}
}

// TestGetCluster_RequiresKubeContext covers the only remaining required field.
func TestGetCluster_RequiresKubeContext(t *testing.T) {
	setupRemotesConfig(t, "clusters:\n  noctx:\n    registries:\n      - registry.example.com\n")
	t.Cleanup(resetViper)

	if _, err := GetCluster("noctx"); err == nil || !strings.Contains(err.Error(), "kube-context") {
		t.Errorf("GetCluster() error = %v, want a missing kube-context error", err)
	}
	errs := ValidateConfig()
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), `"kube-context"`) {
		t.Errorf("ValidateConfig() = %v, want one missing kube-context error", errs)
	}
}
