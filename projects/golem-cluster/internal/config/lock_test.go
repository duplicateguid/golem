package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const writers = 20

func lock(t *testing.T, dir string) func() {
	t.Helper()
	unlock, err := Lock(context.Background(), dir)
	if err != nil {
		t.Fatalf("Lock() error = %v", err)
	}
	return unlock
}

func addOne(dir, name string) error {
	unlock, err := Lock(context.Background(), dir)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := Load(dir)
	if err != nil {
		return err
	}
	if err := f.Add(name, Cluster{KubeContext: name}); err != nil {
		return err
	}
	return f.Save()
}

func TestLockedEditsAreNotLost(t *testing.T) {
	dir := writeConfig(t, sample)
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := range writers {
		wg.Go(func() { errs[i] = addOne(dir, fmt.Sprintf("c%02d", i)) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("add errors = %v", err)
	}
	if got := len(load(t, dir).Names()); got != writers+2 {
		t.Errorf("%d clusters, want %d", got, writers+2)
	}
}

func TestLockWaitsForTheHolder(t *testing.T) {
	dir := writeConfig(t, oneCluster)
	release := lock(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 3*lockPoll)
	defer cancel()
	_, err := Lock(ctx, dir)
	if !errors.Is(err, errLockBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Lock() while held error = %v", err)
	}

	done := make(chan error, 1)
	go func() {
		unlock, err := Lock(context.Background(), dir)
		if err == nil {
			unlock()
		}
		done <- err
	}()
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Lock() after release error = %v", err)
		}
	case <-time.After(lockWait):
		t.Fatal("Lock() did not return after release")
	}
}

func TestLockFileSitsBesideTheResolvedTarget(t *testing.T) {
	realDir := writeConfig(t, oneCluster)
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(realDir, FileName), filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	lock(t, dir)()
	if _, err := os.Stat(filepath.Join(realDir, FileName+lockSuffix)); err != nil {
		t.Errorf("lock file: %v", err)
	}
}

func TestLockCreatesTheConfigDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made")
	lock(t, dir)()
	assertMode(t, filepath.Join(dir, FileName+lockSuffix), lockMode)
}

func TestLockFailures(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loop := t.TempDir()
	if err := os.Symlink(FileName, filepath.Join(loop, FileName)); err != nil {
		t.Fatal(err)
	}
	taken := writeConfig(t, oneCluster)
	if err := os.Mkdir(filepath.Join(taken, FileName+lockSuffix), 0o700); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		dir     string
		wantErr string
	}{
		{name: "no directory", dir: "", wantErr: "GOLEM_CONFIG_DIR"},
		{name: "symlink loop", dir: loop, wantErr: "symbolic links"},
		{name: "directory cannot be made", dir: filepath.Join(file, "below"), wantErr: "not a directory"},
		{name: "lock path is a directory", dir: taken, wantErr: "is a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Lock(context.Background(), tt.dir); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Lock() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// A writer that takes no lock, such as an editor, may truncate and then write,
// so a load can see an empty or partial file.
func TestSaveRefusesAFileThatChanged(t *testing.T) {
	tests := []struct {
		name   string
		before *string
		after  *string
	}{
		{name: "rewritten", before: ptr(oneCluster), after: ptr(oneCluster + "other: 1\n")},
		{name: "loaded while truncated", before: ptr(""), after: ptr(oneCluster)},
		{name: "truncated", before: ptr(oneCluster), after: ptr("")},
		{name: "created", after: ptr("")},
		{name: "removed", before: ptr("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, FileName)
			put(t, path, tt.before)
			f := load(t, dir)
			if err := f.Add("vega", Cluster{KubeContext: "v"}); err != nil {
				t.Fatal(err)
			}
			put(t, path, tt.after)

			if err := f.Save(); !errors.Is(err, errChanged) {
				t.Fatalf("Save() error = %v", err)
			}
			got, err := readContent(path)
			if err != nil || (got == nil) != (tt.after == nil) || (tt.after != nil && string(got) != *tt.after) {
				t.Errorf("content = %q, %v", got, err)
			}
		})
	}
}

// put writes content to path, or removes path when content is nil.
func put(t *testing.T, path string, content *string) {
	t.Helper()
	if content == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path, []byte(*content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnchangedReadError(t *testing.T) {
	f := load(t, writeConfig(t, oneCluster))
	if err := f.unchanged(t.TempDir()); err == nil || errors.Is(err, errChanged) {
		t.Errorf("unchanged() error = %v", err)
	}
}
