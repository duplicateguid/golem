package deploy

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// TestRemovedFlagsProduceGuidance is the acceptance check that a removed flag
// explains itself. Cobra's own message for an unrecognised flag is
// "unknown flag: --overrides", which tells someone whose pipeline just broke
// that their command is malformed rather than that the mechanism moved. The
// removal is only a forcing function if it names its replacement.
func TestRemovedFlagsProduceGuidance(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"on deploy chart", []string{"chart", "my-app", "--overrides", "custom.yaml"}},
		{"on deploy chart with = form", []string{"chart", "my-app", "--overrides=custom.yaml"}},
		{"on deploy charts", []string{"charts", "--overrides", "custom.yaml"}},
		{"on root deploy", []string{"--overrides", "custom.yaml"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewDeployCmd(testDeps())
			cmd.SetArgs(tt.args)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected an error for a removed flag, got nil")
			}
			msg := err.Error()

			if strings.Contains(msg, "unknown flag") {
				t.Errorf("error still reads as a bare unknown flag: %q", msg)
			}
			for _, want := range []string{"--overrides", "removed", "--profile"} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not mention %q", msg, want)
				}
			}
		})
	}
}

// TestRemovedFlagErrorLeavesOtherErrorsAlone guards the rewrite against
// swallowing unrelated parse failures, which would turn a genuine typo into a
// misleading migration hint.
func TestRemovedFlagErrorLeavesOtherErrorsAlone(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"nil error", nil},
		{"unrelated flag", errors.New("unknown flag: --wibble")},
		{"not a flag error", errors.New("cluster configuration error: boom")},
		{"shorthand", errors.New("unknown shorthand flag: 'q' in -q")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := removedFlagError(nil, tt.err)
			if !errors.Is(got, tt.err) {
				t.Errorf("removedFlagError rewrote an unrelated error: %v -> %v", tt.err, got)
			}
		})
	}
}

// TestRemovedFlagMessageSurvivesSentenceCasing pins the message shape against a
// defect this actually hit: the CLI's error renderer upper-cases the first
// character of a message, so an error that opens with the flag name is printed
// as "--Overrides was removed" — naming a flag that never existed and defeating
// the point of the guidance. The message must therefore not start with the flag.
func TestRemovedFlagMessageSurvivesSentenceCasing(t *testing.T) {
	err := removedFlagError(nil, errors.New("unknown flag: --overrides"))
	if err == nil {
		t.Fatal("expected a rewritten error")
	}
	msg := err.Error()

	if strings.HasPrefix(msg, "--") {
		t.Errorf("message starts with the flag name and will be sentence-cased into a wrong flag: %q", msg)
	}
	if !strings.Contains(msg, "--overrides") {
		t.Errorf("message %q does not name the removed flag verbatim", msg)
	}
	if strings.Contains(msg, "--Overrides") {
		t.Errorf("message %q names a flag that does not exist", msg)
	}
}

func TestRemovedFlagNames(t *testing.T) {
	got := removedFlagNames()
	want := []string{"overrides"}
	if len(got) != len(want) {
		t.Fatalf("removedFlagNames() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("removedFlagNames()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
