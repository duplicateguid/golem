package skills

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- RegisterMarketplace ----------

func TestRegisterMarketplace_Success(t *testing.T) {
	tmpHome := t.TempDir()
	origExecCommand := execCommand
	origLookPath := lookPathFn
	origHomeDir := homeDir
	t.Cleanup(func() { execCommand = origExecCommand; lookPathFn = origLookPath; homeDir = origHomeDir })

	homeDir = func() (string, error) { return tmpHome, nil }

	callLog := make([]string, 0)
	lookPathFn = func(file string) (string, error) {
		switch file {
		case "gh":
			return "/usr/bin/gh", nil
		case "copilot":
			return "/usr/bin/copilot", nil
		default:
			return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
		}
	}
	execCommand = func(name string, args ...string) (string, error) {
		callLog = append(callLog, name+" "+strings.Join(args, " "))
		if name == "/usr/bin/gh" && len(args) >= 4 && args[0] == "repo" && args[1] == "clone" {
			// Simulate a successful clone by creating .git dir.
			// args: repo clone <owner/repo> <cloneDir> -- --depth 1
			cloneDir := args[3]
			if err := os.MkdirAll(filepath.Join(cloneDir, ".git"), 0755); err != nil {
				t.Fatal(err)
			}
			return "", nil
		}
		if name == "/usr/bin/copilot" && len(args) >= 4 && args[2] == "add" {
			return "Added marketplace", nil
		}
		return "", nil
	}

	msgs, err := RegisterMarketplace()
	if err != nil {
		t.Fatalf("RegisterMarketplace() error = %v", err)
	}

	if len(msgs) == 0 {
		t.Fatal("expected messages from RegisterMarketplace")
	}

	// Should have cloned and registered.
	foundClone := false
	foundRegister := false
	for _, msg := range msgs {
		if strings.Contains(msg, "Cloned marketplace") {
			foundClone = true
		}
		if strings.Contains(msg, "Registered") {
			foundRegister = true
		}
	}
	if !foundClone {
		t.Errorf("expected clone message, got: %v", msgs)
	}
	if !foundRegister {
		t.Errorf("expected registration message, got: %v", msgs)
	}

	// Should include install hint.
	foundInstall := false
	for _, msg := range msgs {
		if strings.Contains(msg, "copilot plugin install") {
			foundInstall = true
			break
		}
	}
	if !foundInstall {
		t.Errorf("expected install hint in messages, got: %v", msgs)
	}
}

func TestRegisterMarketplace_CorruptCloneDir(t *testing.T) {
	tmpHome := t.TempDir()
	origExecCommand := execCommand
	origLookPath := lookPathFn
	origHomeDir := homeDir
	t.Cleanup(func() { execCommand = origExecCommand; lookPathFn = origLookPath; homeDir = origHomeDir })

	homeDir = func() (string, error) { return tmpHome, nil }

	// Pre-create clone dir WITHOUT .git to simulate a corrupted/partial clone.
	cloneDir := filepath.Join(tmpHome, defaultCopilotDir, marketplacesSubdir, marketplaceName())
	if err := os.MkdirAll(cloneDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Drop a stale file to prove the dir is removed and re-cloned.
	if err := os.WriteFile(filepath.Join(cloneDir, "stale.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	lookPathFn = func(file string) (string, error) {
		switch file {
		case "gh":
			return "/usr/bin/gh", nil
		case "copilot":
			return "/usr/bin/copilot", nil
		default:
			return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
		}
	}
	execCommand = func(name string, args ...string) (string, error) {
		if name == "/usr/bin/gh" && len(args) >= 4 && args[0] == "repo" && args[1] == "clone" {
			dir := args[3]
			if err := os.MkdirAll(filepath.Join(dir, ".git"), 0755); err != nil {
				t.Fatal(err)
			}
			return "", nil
		}
		if name == "/usr/bin/copilot" {
			return "Added marketplace", nil
		}
		return "", nil
	}

	msgs, err := RegisterMarketplace()
	if err != nil {
		t.Fatalf("RegisterMarketplace() error = %v", err)
	}

	foundReclone := false
	for _, msg := range msgs {
		if strings.Contains(msg, "Re-cloned") {
			foundReclone = true
			break
		}
	}
	if !foundReclone {
		t.Errorf("expected re-clone message for stale dir, got: %v", msgs)
	}

	// Stale file should be gone.
	if _, err := os.Stat(filepath.Join(cloneDir, "stale.txt")); err == nil {
		t.Error("stale file should have been removed during re-clone")
	}
}

func TestRegisterMarketplace_AlreadyRegistered(t *testing.T) {
	tmpHome := t.TempDir()
	origExecCommand := execCommand
	origLookPath := lookPathFn
	origHomeDir := homeDir
	t.Cleanup(func() { execCommand = origExecCommand; lookPathFn = origLookPath; homeDir = origHomeDir })

	homeDir = func() (string, error) { return tmpHome, nil }

	// Pre-create clone dir to simulate existing clone.
	cloneDir := filepath.Join(tmpHome, defaultCopilotDir, marketplacesSubdir, marketplaceName())
	if err := os.MkdirAll(filepath.Join(cloneDir, ".git"), 0755); err != nil {
		t.Fatal(err)
	}

	lookPathFn = func(file string) (string, error) {
		switch file {
		case "gh":
			return "/usr/bin/gh", nil
		case "copilot":
			return "/usr/bin/copilot", nil
		default:
			return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
		}
	}
	execCommand = func(name string, args ...string) (string, error) {
		if name == "git" && len(args) >= 3 && args[2] == "pull" {
			return "", nil
		}
		if name == "/usr/bin/copilot" && len(args) >= 4 && args[2] == "add" {
			return "marketplace already registered", &fakeExitError{}
		}
		return "", nil
	}

	msgs, err := RegisterMarketplace()
	if err != nil {
		t.Fatalf("RegisterMarketplace() error = %v", err)
	}

	found := false
	for _, msg := range msgs {
		if strings.Contains(msg, "already registered") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'already registered' message, got: %v", msgs)
	}
}

func TestRegisterMarketplace_NoGhCLI(t *testing.T) {
	origLookPath := lookPathFn
	t.Cleanup(func() { lookPathFn = origLookPath })

	lookPathFn = func(file string) (string, error) {
		return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
	}

	msgs, err := RegisterMarketplace()
	if err != nil {
		t.Fatalf("RegisterMarketplace() error = %v", err)
	}

	found := false
	for _, msg := range msgs {
		if strings.Contains(msg, "gh not found on PATH") && strings.Contains(msg, "gol tools install gh") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected manual instructions when gh not found, got: %v", msgs)
	}
}

func TestRegisterMarketplace_NoCopilotCLI(t *testing.T) {
	tmpHome := t.TempDir()
	origExecCommand := execCommand
	origLookPath := lookPathFn
	origHomeDir := homeDir
	t.Cleanup(func() { execCommand = origExecCommand; lookPathFn = origLookPath; homeDir = origHomeDir })

	homeDir = func() (string, error) { return tmpHome, nil }

	lookPathFn = func(file string) (string, error) {
		if file == "gh" {
			return "/usr/bin/gh", nil
		}
		return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
	}
	execCommand = func(name string, args ...string) (string, error) {
		if name == "/usr/bin/gh" && len(args) >= 4 && args[0] == "repo" && args[1] == "clone" {
			// args: repo clone <owner/repo> <cloneDir> -- --depth 1
			cloneDir := args[3]
			if err := os.MkdirAll(filepath.Join(cloneDir, ".git"), 0755); err != nil {
				t.Fatal(err)
			}
			return "", nil
		}
		return "", nil
	}

	msgs, err := RegisterMarketplace()
	if err != nil {
		t.Fatalf("RegisterMarketplace() error = %v", err)
	}

	foundManual := false
	for _, msg := range msgs {
		if strings.Contains(msg, "Copilot CLI not found") {
			foundManual = true
			break
		}
	}
	if !foundManual {
		t.Errorf("expected manual copilot instructions, got: %v", msgs)
	}
}

// fakeExitError implements the error interface to simulate exec failures.
type fakeExitError struct{}

func (e *fakeExitError) Error() string { return "exit status 1" }
