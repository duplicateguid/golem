package generators

import (
	"strings"
	"testing"
)

// grNewCtx builds a minimal WizardContext usable by the prompt tests.
func grNewCtx() *WizardContext {
	return &WizardContext{
		Root:     "",
		Projects: []string{"api"},
		Mapping:  make(ArtifactMapping),
		Existing: make(map[string]bool),
	}
}

// grPromptGen pairs a generator's name with a freshly constructed instance so
// each subtest exercises Prompt() in isolation.
type grPromptGen struct {
	name string
	gen  Generator
}

// grPromptGenerators returns one instance of every generator whose Prompt()
// follows the "confirmed short-circuit else huh.NewConfirm().Run()" shape.
func grPromptGenerators() []grPromptGen {
	ctx := grNewCtx()
	return []grPromptGen{
		{"ci-orchestrator", NewCIOrchestratorGenerator(ctx)},
		{"ghpages", NewGHPagesWorkflowGenerator(ctx)},
		{"helm", NewHelmWorkflowGenerator(ctx)},
		{"build-projects", NewBuildProjectsGenerator(ctx)},
		{"sonar", NewSonarGenerator(ctx)},
		{"gitignore", NewGitignoreGenerator(ctx)},
		{"taskfile", NewTaskfileGenerator(ctx)},
		{"docs", NewDocsGenerator()},
	}
}

// TestGrPromptConfirmedShortCircuits verifies that pre-confirming a generator
// makes Prompt() return nil without touching the interactive huh confirm — the
// path the wizard relies on after the multi-select opt-in.
func TestGrPromptConfirmedShortCircuits(t *testing.T) {
	for _, tc := range grPromptGenerators() {
		t.Run(tc.name, func(t *testing.T) {
			tc.gen.SetConfirmed(true)
			if err := tc.gen.Prompt(); err != nil {
				t.Fatalf("%s: confirmed Prompt() should be nil, got %v", tc.name, err)
			}
		})
	}
}

// TestGrPromptUnconfirmedReturnsTTYError verifies that without pre-confirmation
// Prompt() reaches the interactive huh confirm, which fails fast offline (no
// /dev/tty) rather than hanging. We assert an error is surfaced and mentions the
// TTY, not the exact wording, so it stays robust across huh versions.
func TestGrPromptUnconfirmedReturnsTTYError(t *testing.T) {
	for _, tc := range grPromptGenerators() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.gen.Prompt()
			if err == nil {
				t.Fatalf("%s: unconfirmed Prompt() should error offline", tc.name)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "tty") {
				t.Errorf("%s: expected a TTY-related error, got %q", tc.name, err.Error())
			}
		})
	}
}

// TestGrDockerPrompt exercises every reachable branch of the Docker generator's
// bespoke Prompt(): the top-level confirm, the "no projects to map" early
// return, the per-container multi-select loop, and the empty-container loop that
// falls through to the final nil return.
func TestGrDockerPrompt(t *testing.T) {
	tests := []struct {
		name       string
		confirmed  bool
		projects   []string
		containers []string
		wantErr    bool
		wantTTY    bool
	}{
		{
			name:      "unconfirmed hits confirm and errors offline",
			confirmed: false,
			projects:  []string{"api"},
			wantErr:   true,
			wantTTY:   true,
		},
		{
			name:      "confirmed but no projects returns nil",
			confirmed: true,
			projects:  nil,
			wantErr:   false,
		},
		{
			name:       "confirmed with projects and containers hits multiselect",
			confirmed:  true,
			projects:   []string{"api", "worker"},
			containers: []string{"runner"},
			wantErr:    true,
			wantTTY:    true,
		},
		{
			name:       "confirmed with projects but no containers returns nil",
			confirmed:  true,
			projects:   []string{"api"},
			containers: nil,
			wantErr:    false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &WizardContext{
				Projects:   tc.projects,
				Containers: tc.containers,
				Mapping:    make(ArtifactMapping),
			}
			gen := NewDockerWorkflowGenerator(ctx)
			gen.SetConfirmed(tc.confirmed)

			err := gen.Prompt()
			if tc.wantErr && err == nil {
				t.Fatalf("expected an error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if tc.wantTTY && err != nil && !strings.Contains(strings.ToLower(err.Error()), "tty") {
				t.Errorf("expected a TTY-related error, got %q", err.Error())
			}
			// The multiselect never completes offline, so no mapping is recorded.
			if ctx.Mapping.HasArtifacts() {
				t.Errorf("no artifact mapping should be recorded when the prompt aborts")
			}
		})
	}
}
