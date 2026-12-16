package builder

import (
	"path/filepath"
	"testing"
)

func TestArgLineDeclares(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{"exact with default", "ARG GOLEM_IMAGE_MODE=auto", true},
		{"exact without default", "ARG GOLEM_IMAGE_MODE", true},
		{"indented", "   ARG GOLEM_IMAGE_MODE=auto", true},
		{"lowercase directive", "arg GOLEM_IMAGE_MODE=auto", true},
		{"multiple operands", "ARG FOO=1 GOLEM_IMAGE_MODE=auto BAR", true},
		{"different arg", "ARG AQUA_VERSION=v2.60.1", false},
		{"prefix only", "ARG GOLEM_IMAGE_MODE_EXTRA=1", false},
		{"substring in value", "ARG OTHER=GOLEM_IMAGE_MODE", false},
		{"not an arg", "ENV GOLEM_IMAGE_MODE=auto", false},
		{"comment", "# ARG GOLEM_IMAGE_MODE=auto", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := argLineDeclares(tt.line, ImageModeArg); got != tt.want {
				t.Errorf("argLineDeclares(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

func TestDeclaresBuildArg(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{"declared", "FROM alpine\nARG GOLEM_IMAGE_MODE=auto\nRUN true\n", true},
		{"declared late", "FROM alpine\nRUN true\nARG GOLEM_IMAGE_MODE\n", true},
		{"absent", "FROM alpine\nARG VERSION=1\nRUN true\n", false},
		{"empty file", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := declaresBuildArg(writeDockerfile(t, tt.content), ImageModeArg)
			if err != nil {
				t.Fatalf("declaresBuildArg: unexpected error %v", err)
			}
			if got != tt.want {
				t.Errorf("declaresBuildArg = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDeclaresBuildArgMissingFileIsNotAnError(t *testing.T) {
	got, err := declaresBuildArg(filepath.Join(t.TempDir(), "absent"), ImageModeArg)
	if err != nil {
		t.Fatalf("missing Dockerfile should not error, got %v", err)
	}
	if got {
		t.Error("missing Dockerfile should declare nothing")
	}
}

func TestDeclaresBuildArgUnreadable(t *testing.T) {
	dir := t.TempDir()
	if _, err := declaresBuildArg(dir, ImageModeArg); err == nil {
		t.Fatal("expected an error reading a directory as a Dockerfile")
	}
}

func TestBuildImageModeArgs(t *testing.T) {
	const declared = "FROM alpine\nARG GOLEM_IMAGE_MODE=auto\n"
	const undeclared = "FROM alpine\nARG VERSION=1\n"

	tests := []struct {
		name    string
		content string
		ci      bool
		want    []string
	}{
		{
			name:    "CI and declared passes published",
			content: declared,
			ci:      true,
			want:    []string{dockerBuildArgFlag, ImageModeArg + "=" + ImageModePublished},
		},
		{"CI but undeclared passes nothing", undeclared, true, nil},
		{"declared but not CI passes nothing", declared, false, nil},
		{"neither", undeclared, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := isCIFn
			isCIFn = func() bool { return tt.ci }
			defer func() { isCIFn = original }()

			got, err := buildImageModeArgs(writeDockerfile(t, tt.content))
			if err != nil {
				t.Fatalf("buildImageModeArgs: unexpected error %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("buildImageModeArgs = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("buildImageModeArgs = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestBuildImageModeArgsPropagatesParseError(t *testing.T) {
	original := isCIFn
	isCIFn = func() bool { return true }
	defer func() { isCIFn = original }()

	if _, err := buildImageModeArgs(t.TempDir()); err == nil {
		t.Fatal("expected an error when the Dockerfile cannot be read")
	}
}
