package builder

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// longLine returns a single line that exceeds bufio.Scanner's maximum token
// size, which forces every scanner-based parser to report an error.
func longLine() []byte {
	return append([]byte(strings.Repeat("a", bufio.MaxScanTokenSize+1)), '\n')
}

func TestDockerfileParsers_ReportScannerErrors(t *testing.T) {
	tests := []struct {
		name  string
		file  string
		parse func(path string) error
	}{
		{
			name: "ParseDependsOn",
			file: "Dockerfile",
			parse: func(path string) error {
				_, err := ParseDependsOn(path)
				return err
			},
		},
		{
			name: "ParseCopySources",
			file: "Dockerfile",
			parse: func(path string) error {
				_, err := ParseCopySources(path)
				return err
			},
		},
		{
			name: "ParseAliases",
			file: AliasesFile,
			parse: func(path string) error {
				_, err := ParseAliases(filepath.Join(filepath.Dir(path), "Dockerfile"))
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.file)
			if err := os.WriteFile(path, longLine(), 0644); err != nil {
				t.Fatalf("setup: %v", err)
			}

			err := tt.parse(path)
			if err == nil {
				t.Fatal("parser error = nil, want a scanner failure")
			}
			if !strings.Contains(err.Error(), "reading") {
				t.Errorf("parser error = %v, want it to mention reading the file", err)
			}
		})
	}
}

func TestValidateContainerDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{"existing directory", dir, ""},
		{"missing directory", filepath.Join(dir, "absent"), "does not exist"},
		{"regular file", file, "is not a directory"},
		{"path nested under a file", filepath.Join(file, "nested"), "reading container directory"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateContainerDir(tt.path, tt.path)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validateContainerDir() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateContainerDir() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("validateContainerDir() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseDockerfileEntry_PropagatesParseFailures(t *testing.T) {
	tests := []struct {
		name       string
		badFile    string
		wantErrSub string
	}{
		{"depends-on parse failure", "Dockerfile", "depends-on"},
		{"aliases parse failure", AliasesFile, "aliases"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			absDir := t.TempDir()
			imgDir := filepath.Join(absDir, "img")
			if err := os.MkdirAll(imgDir, 0755); err != nil {
				t.Fatalf("setup: %v", err)
			}
			dockerfile := filepath.Join(imgDir, "Dockerfile")
			if err := os.WriteFile(dockerfile, []byte("FROM scratch\n"), 0644); err != nil {
				t.Fatalf("setup: %v", err)
			}
			if err := os.WriteFile(filepath.Join(imgDir, tt.badFile), longLine(), 0644); err != nil {
				t.Fatalf("setup: %v", err)
			}

			entries, err := os.ReadDir(imgDir)
			if err != nil {
				t.Fatalf("setup: %v", err)
			}
			var entry os.DirEntry
			for _, e := range entries {
				if e.Name() == "Dockerfile" {
					entry = e
				}
			}

			_, skip, err := parseDockerfileEntry(absDir, dockerfile, entry)
			if err == nil {
				t.Fatalf("parseDockerfileEntry() error = nil, want %q", tt.wantErrSub)
			}
			if skip {
				t.Error("parseDockerfileEntry() skip = true, want false on a parse failure")
			}
			if !strings.Contains(err.Error(), tt.wantErrSub) {
				t.Errorf("parseDockerfileEntry() error = %v, want it to contain %q", err, tt.wantErrSub)
			}
		})
	}
}

func TestParseDockerfileEntry_SkipsNonImages(t *testing.T) {
	absDir := t.TempDir()
	rootDockerfile := filepath.Join(absDir, "Dockerfile")
	if err := os.WriteFile(rootDockerfile, []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(absDir, "sub"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	entries, err := os.ReadDir(absDir)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}

	for _, entry := range entries {
		t.Run(entry.Name(), func(t *testing.T) {
			_, skip, err := parseDockerfileEntry(absDir, filepath.Join(absDir, entry.Name()), entry)
			if err != nil {
				t.Fatalf("parseDockerfileEntry() error = %v", err)
			}
			if !skip {
				t.Error("parseDockerfileEntry() skip = false, want true")
			}
		})
	}
}

func TestFindOne_ErrorPaths(t *testing.T) {
	containerDir := t.TempDir()
	// A directory named "Dockerfile" must not be treated as an image.
	dirImage := filepath.Join(containerDir, "dirimg", "Dockerfile")
	if err := os.MkdirAll(dirImage, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	tests := []struct {
		name    string
		dir     string
		image   string
		wantErr string
	}{
		{"unknown image", containerDir, "absent", "no container image"},
		{"directory named Dockerfile is not an image", containerDir, "dirimg", "no container image"},
		{"missing container directory", filepath.Join(containerDir, "absent"), "img", "does not exist"},
		{"invalid image name", containerDir, "../escape", "invalid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img, err := FindOne(tt.dir, tt.image)
			if err == nil {
				t.Fatalf("FindOne() = %+v, want error %q", img, tt.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), tt.wantErr) {
				t.Errorf("FindOne() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestPushImage_AliasFailurePropagates(t *testing.T) {
	img := DockerImage{Name: "myimage", Aliases: []string{"alias-one"}}

	tests := []struct {
		name       string
		failAfter  int
		releaseTag string
	}{
		{name: "alias semver tag fails", failAfter: 6},
		{name: "alias release tag fails", failAfter: 8, releaseTag: "rc1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := errors.New("docker refused")
			count := 0
			orig := Runner
			Runner = &conditionalErrRunner{
				fakeRunner: &fakeRunner{},
				failAfter:  tt.failAfter,
				err:        want,
				count:      &count,
			}
			defer func() { Runner = orig }()

			err := PushImage(img, "1.2.3", "1.2.3", tt.releaseTag, "registry.example.com", PushOptions{})
			if err == nil {
				t.Fatal("PushImage() error = nil, want the alias push failure to propagate")
			}
			if !errors.Is(err, want) {
				t.Errorf("PushImage() error = %v, want it to wrap %v", err, want)
			}
		})
	}
}

func TestPushImage_PushesAliasTagSet(t *testing.T) {
	img := DockerImage{Name: "myimage", Aliases: []string{"alias-one"}}

	fake, restore := installFakeRunner(nil)
	defer restore()

	if err := PushImage(img, "1.2.3", "1.2.3", "", "registry.example.com", PushOptions{}); err != nil {
		t.Fatalf("PushImage() error = %v", err)
	}

	var pushedAlias bool
	for _, args := range fake.Args {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "push") && strings.Contains(joined, "alias-one:1.2.3") {
			pushedAlias = true
		}
	}
	if !pushedAlias {
		t.Errorf("recorded commands %v, want a push of registry.example.com/alias-one:1.2.3", fake.Args)
	}
}
