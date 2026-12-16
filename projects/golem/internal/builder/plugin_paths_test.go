package builder

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunPluginBuildTask(t *testing.T) {
	// blockedWorkdir makes os.Getwd fail via the injectable seam.
	getwdErr := errors.New("cwd is gone")
	runnerErr := errors.New("task build failed")

	tests := []struct {
		name           string
		writeTaskfile  bool
		getwdErr       error
		runnerErr      error
		skipValidation bool
		wantErr        string
	}{
		{
			name:          "runs the plugin build task",
			writeTaskfile: true,
		},
		{
			name:           "passes the skip-validation flag through the environment",
			writeTaskfile:  true,
			skipValidation: true,
		},
		{
			name:    "missing Taskfile is reported",
			wantErr: "Taskfile.yml not found",
		},
		{
			name:          "working directory failure is reported",
			writeTaskfile: true,
			getwdErr:      getwdErr,
			wantErr:       "getting working directory",
		},
		{
			name:          "runner failure propagates",
			writeTaskfile: true,
			runnerErr:     runnerErr,
			wantErr:       "task build failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectDir := t.TempDir()
			workDir := t.TempDir()
			if tt.writeTaskfile {
				taskfile := filepath.Join(projectDir, "Taskfile.yml")
				if err := os.WriteFile(taskfile, []byte("version: '3'\n"), 0644); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}

			fake, restore := installFakeRunner(tt.runnerErr)
			defer restore()
			defer stubGuard(&getwdPluginFn, func() (string, error) {
				return workDir, tt.getwdErr
			})()

			err := runPluginBuildTask(projectDir, tt.skipValidation)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("runPluginBuildTask() error = nil, want %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("runPluginBuildTask() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("runPluginBuildTask() error = %v", err)
			}

			if len(fake.Args) != 1 {
				t.Fatalf("recorded %d invocations, want 1", len(fake.Args))
			}
			args := strings.Join(fake.Args[0], " ")
			if !strings.Contains(args, "--dir "+workDir) {
				t.Errorf("task args = %q, want them to include --dir %s", args, workDir)
			}
			assertSkipValidationEnv(t, fake.Env(0), tt.skipValidation)
		})
	}
}

// assertSkipValidationEnv checks the effective value of SKIP_VALIDATION_ARG in
// the recorded command environment. It never asserts that a variable is
// absent, since the CI build container layers its own environment on top.
func assertSkipValidationEnv(t *testing.T, env []string, wantSet bool) {
	t.Helper()

	const key = "SKIP_VALIDATION_ARG="
	effective := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, key) {
			effective = strings.TrimPrefix(kv, key)
		}
	}

	if wantSet {
		if effective != "--skip-validation" {
			t.Errorf("SKIP_VALIDATION_ARG = %q, want %q", effective, "--skip-validation")
		}
		return
	}
	if effective == "--skip-validation" {
		t.Errorf("SKIP_VALIDATION_ARG = %q, want it unset for a validating build", effective)
	}
}

func TestBuildPlugin_PropagatesStageFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, opts *PluginBuildOptions)
		version func(string) (string, error)
		build   func(string, bool) error
		wantErr string
	}{
		{
			name: "version read failure",
			version: func(string) (string, error) {
				return "", errors.New("no version.yaml")
			},
			wantErr: "reading plugin version",
		},
		{
			name:    "build task failure",
			build:   func(string, bool) error { return errors.New("task exploded") },
			wantErr: "plugin build task failed",
		},
		{
			name: "manifest stamping failure",
			setup: func(t *testing.T, opts *PluginBuildOptions) {
				// No plugin.yaml written, so stamping cannot read it.
				opts.ProjectDir = t.TempDir()
			},
			wantErr: "stamping plugin version",
		},
		{
			name: "artifact directory creation failure",
			setup: func(t *testing.T, opts *PluginBuildOptions) {
				setupPluginManifest(t, opts.ProjectDir)
				blocker := filepath.Join(t.TempDir(), "blocker")
				if err := os.WriteFile(blocker, []byte("not a dir"), 0600); err != nil {
					t.Fatalf("setup: %v", err)
				}
				opts.ArtifactDir = filepath.Join(blocker, "artifacts")
			},
			wantErr: "creating artifact dir",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := PluginBuildOptions{
				ProjectDir:  t.TempDir(),
				PluginName:  "test-plugin",
				ArtifactDir: filepath.Join(t.TempDir(), "artifacts"),
			}
			if tt.setup != nil {
				tt.setup(t, &opts)
			} else {
				setupPluginManifest(t, opts.ProjectDir)
			}

			version := tt.version
			if version == nil {
				version = func(string) (string, error) { return "1.2.3", nil }
			}
			build := tt.build
			if build == nil {
				build = func(string, bool) error { return nil }
			}
			defer stubGuard(&readVersionYAMLFn, version)()
			defer stubGuard(&runPluginBuildTaskFn, build)()

			err := BuildPlugin(opts)
			if err == nil {
				t.Fatalf("BuildPlugin() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("BuildPlugin() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// setupPluginManifest writes a minimal stampable plugin.yaml into dir.
func setupPluginManifest(t *testing.T, dir string) {
	t.Helper()
	manifest := "name: test-plugin\nversion: 0.0.0\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifest), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
}

func TestStampPluginVersion_RejectsMalformedManifests(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		wantErr  string
	}{
		{"empty document", "", "invalid manifest structure"},
		{"root is a sequence", "- one\n- two\n", "manifest root is not a mapping"},
		{"unparseable yaml", "name: [unterminated\n", "parsing manifest"},
		{"no version field", "name: test-plugin\n", "version field not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "plugin.yaml")
			if err := os.WriteFile(path, []byte(tt.manifest), 0644); err != nil {
				t.Fatalf("setup: %v", err)
			}

			err := stampPluginVersion(path, "1.2.3")
			if err == nil {
				t.Fatalf("stampPluginVersion() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("stampPluginVersion() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestStampPluginVersion_MissingManifest(t *testing.T) {
	err := stampPluginVersion(filepath.Join(t.TempDir(), "absent.yaml"), "1.2.3")
	if err == nil {
		t.Fatal("stampPluginVersion() error = nil, want a read failure")
	}
	if !strings.Contains(err.Error(), "reading manifest") {
		t.Errorf("stampPluginVersion() error = %v, want it to mention reading manifest", err)
	}
}

func TestCreatePluginTarGz_OutputPathFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a dir"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	err := createPackageTarGz(t.TempDir(), filepath.Join(blocker, "plugin.tar.gz"), nil)
	if err == nil {
		t.Fatal("createPackageTarGz() error = nil, want a tar-creation failure")
	}
	if !strings.Contains(err.Error(), "creating tar file") {
		t.Errorf("createPackageTarGz() error = %v, want it to mention creating tar file", err)
	}
}

func TestCreatePluginTarGz_MissingSourceDir(t *testing.T) {
	out := filepath.Join(t.TempDir(), "plugin.tar.gz")

	if err := createPackageTarGz(filepath.Join(t.TempDir(), "absent"), out, nil); err == nil {
		t.Fatal("createPackageTarGz() error = nil, want a walk failure for a missing source")
	}
}

func TestAddToTar(t *testing.T) {
	t.Run("symlinks are skipped", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target")
		if err := os.WriteFile(target, []byte("content"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		link := filepath.Join(dir, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		info, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("setup: %v", err)
		}

		out := filepath.Join(dir, "out.tar")
		f, err := os.Create(out)
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
		tw := tar.NewWriter(f)

		if err := addToTar(tw, link, "link", info); err != nil {
			t.Fatalf("addToTar() error = %v", err)
		}
		if err := tw.Close(); err != nil {
			t.Fatalf("closing tar: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("closing file: %v", err)
		}

		if entries := tarEntryNames(t, out); len(entries) != 0 {
			t.Errorf("tar contains %v, want no entries for a symlink", entries)
		}
	})

	t.Run("unreadable source file is reported", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "file")
		if err := os.WriteFile(src, []byte("content"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		info, err := os.Stat(src)
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
		// Remove the file after capturing its info so the open fails.
		if err := os.Remove(src); err != nil {
			t.Fatalf("setup: %v", err)
		}

		f, err := os.Create(filepath.Join(dir, "out.tar"))
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
		defer func() { _ = f.Close() }()
		tw := tar.NewWriter(f)
		defer func() { _ = tw.Close() }()

		err = addToTar(tw, src, "file", info)
		if err == nil {
			t.Fatal("addToTar() error = nil, want an open failure")
		}
		if !strings.Contains(err.Error(), "opening file") {
			t.Errorf("addToTar() error = %v, want it to mention opening the file", err)
		}
	})

	t.Run("directories are recorded without content", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "sub")
		if err := os.MkdirAll(sub, 0755); err != nil {
			t.Fatalf("setup: %v", err)
		}
		info, err := os.Stat(sub)
		if err != nil {
			t.Fatalf("setup: %v", err)
		}

		out := filepath.Join(dir, "out.tar")
		f, err := os.Create(out)
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
		tw := tar.NewWriter(f)

		if err := addToTar(tw, sub, "sub", info); err != nil {
			t.Fatalf("addToTar() error = %v", err)
		}
		if err := tw.Close(); err != nil {
			t.Fatalf("closing tar: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("closing file: %v", err)
		}

		names := tarEntryNames(t, out)
		if len(names) != 1 || names[0] != "sub" {
			t.Errorf("tar entries = %v, want [sub]", names)
		}
	})
}

// tarEntryNames reads an uncompressed tar archive and returns its entry names.
func tarEntryNames(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening tar: %v", err)
	}
	defer func() { _ = f.Close() }()

	var names []string
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if err != nil {
			return names
		}
		names = append(names, hdr.Name)
	}
}

func TestCopyTestResults_DestinationFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, projectDir string) string
	}{
		{
			name: "destination directory cannot be created",
			setup: func(t *testing.T, projectDir string) string {
				blocker := filepath.Join(t.TempDir(), "blocker")
				if err := os.WriteFile(blocker, []byte("not a dir"), 0600); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return blocker
			},
		},
		{
			name: "individual file copy failure is tolerated",
			setup: func(t *testing.T, projectDir string) string {
				artifactDir := t.TempDir()
				// Occupy the destination file path with a directory.
				dst := filepath.Join(artifactDir, dirTestResults, "report.xml")
				if err := os.MkdirAll(dst, 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return artifactDir
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectDir := t.TempDir()
			srcDir := filepath.Join(projectDir, dirTestResults)
			if err := os.MkdirAll(srcDir, 0755); err != nil {
				t.Fatalf("setup: %v", err)
			}
			if err := os.WriteFile(filepath.Join(srcDir, "report.xml"), []byte("xml"), 0644); err != nil {
				t.Fatalf("setup: %v", err)
			}

			// copyTestResults is best-effort: it must never panic or fail.
			copyTestResults(projectDir, tt.setup(t, projectDir))
		})
	}
}
