package cmd

import (
	"errors"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

func TestBuildCmd_Exists(t *testing.T) {
	if buildCmd == nil {
		t.Error("buildCmd should be defined")
	}
}

func TestBuildCmd_RegisteredUnderRoot(t *testing.T) {
	found := false
	for _, cmd := range rootCmd.Commands() {
		if cmd.Use == "build" {
			found = true
			break
		}
	}
	if !found {
		t.Error("buildCmd should be registered under rootCmd")
	}
}

func TestBuildCmd_HasExpectedSubcommands(t *testing.T) {
	expected := map[string]bool{
		"charts":   false,
		"dotnet":   false,
		"go":       false,
		"haul":     false,
		"images":   false,
		"java":     false,
		"projects": false,
	}

	for _, sub := range buildCmd.Commands() {
		for name := range expected {
			if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
				expected[name] = true
			}
		}
	}

	for name, found := range expected {
		if !found {
			t.Errorf("buildCmd should have sub-command %q", name)
		}
	}
}

func TestBuildCmd_SubcommandCount(t *testing.T) {
	subs := buildCmd.Commands()
	if len(subs) == 0 {
		t.Error("buildCmd should have at least one sub-command")
	}
}

func TestBuildCmd_HasShortDescription(t *testing.T) {
	if buildCmd.Short == "" {
		t.Error("buildCmd should have a Short description")
	}
}

func TestBuildCmd_HasLongDescription(t *testing.T) {
	if buildCmd.Long == "" {
		t.Error("buildCmd should have a Long description")
	}
}

func TestRunFullBuild(t *testing.T) {
	tests := []struct {
		name           string
		skipValidation bool
		generateSBOM   bool
		mockResult     string
		mockErr        error
		wantErr        bool
	}{
		{
			name:           "success",
			skipValidation: false,
			generateSBOM:   false,
			mockResult:     "1.0.0",
			mockErr:        nil,
			wantErr:        false,
		},
		{
			name:           "error",
			skipValidation: true,
			generateSBOM:   true,
			mockResult:     "",
			mockErr:        errors.New("build failed"),
			wantErr:        true,
		},
		{
			name:           "skip validation success",
			skipValidation: true,
			generateSBOM:   false,
			mockResult:     "2.0.0",
			mockErr:        nil,
			wantErr:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotSkip, gotSBOM bool
			swapFunc(t, &buildRunFullBuildFn, func(_ *taskrunner.TaskRunner, skipVal, genSBOM bool) (string, error) {
				gotSkip = skipVal
				gotSBOM = genSBOM
				return tt.mockResult, tt.mockErr
			})

			result, err := runFullBuild(nil, tt.skipValidation, tt.generateSBOM)
			if (err != nil) != tt.wantErr {
				t.Errorf("runFullBuild() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && result != tt.mockResult {
				t.Errorf("result = %q, want %q", result, tt.mockResult)
			}
			if gotSkip != tt.skipValidation {
				t.Errorf("skipValidation = %v, want %v", gotSkip, tt.skipValidation)
			}
			if gotSBOM != tt.generateSBOM {
				t.Errorf("generateSBOM = %v, want %v", gotSBOM, tt.generateSBOM)
			}
		})
	}
}
