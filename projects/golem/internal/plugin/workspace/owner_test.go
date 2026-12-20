package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// strangerUID is a user that owns none of the test's files.
func strangerUID() int { return os.Getuid() + 1 }

// ownedWorkspace is a directory with a declaration, owned by the test's user.
func ownedWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, DirName, DeclarationFileName), testDecl)
	return root
}

// TestFindIgnoresAWorkspaceOfAnotherUser: a .golem directory someone else
// made does not choose what this user runs, unless the user names it.
func TestFindIgnoresAWorkspaceOfAnotherUser(t *testing.T) {
	// The user id is injected, so this holds for root too.
	root := ownedWorkspace(t)
	sub := mkdir(t, root, "pkg")
	tests := []struct {
		name      string
		opts      FindOpts
		atRoot    bool // the directory named is the workspace itself, not below it
		wantFound bool
		wantWarns int
	}{
		{"owned by the user", FindOpts{}, false, true, 0},
		{"owned by another user", FindOpts{Uid: strangerUID}, false, false, 1},
		{"named explicitly", FindOpts{Uid: strangerUID, Explicit: true}, true, true, 0},
		// --dir exempts the directory it names, not an ancestor it happens to be in.
		{"an ancestor of the directory named", FindOpts{Uid: strangerUID, Explicit: true}, false, false, 1},
		{"the user root", FindOpts{Uid: func() int { return 0 }}, false, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var warns []string
			tt.opts.Warn = func(root, reason string) { warns = append(warns, root+": "+reason) }
			start := sub
			if tt.atRoot {
				start = root
			}
			w, found, err := FindWith(start, "", tt.opts)
			if err != nil || found != tt.wantFound || (found && w.Root != root) {
				t.Fatalf("FindWith = %+v, %v, %v", w, found, err)
			}
			if len(warns) != tt.wantWarns || (tt.wantWarns > 0 && !strings.Contains(warns[0], "--dir")) {
				t.Errorf("warnings = %v, want %d naming --dir", warns, tt.wantWarns)
			}
		})
	}
}

// TestFindIgnoresAForeignWorkspaceWithoutAWarner: ignoring needs no one to
// hear about it.
func TestFindIgnoresAForeignWorkspaceWithoutAWarner(t *testing.T) {
	root := ownedWorkspace(t)
	if _, found, err := FindWith(root, "", FindOpts{Uid: strangerUID}); err != nil || found {
		t.Errorf("FindWith = %v, %v; want it ignored without a warner too", found, err)
	}
}

// TestFindStopsAtHomeByItsRealPath: home reached through a link is still home.
func TestFindStopsAtHomeByItsRealPath(t *testing.T) {
	home := ownedWorkspace(t)
	link := filepath.Join(t.TempDir(), "homelink")
	if err := os.Symlink(home, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if _, found, err := FindWith(home, link, FindOpts{}); err != nil || found {
		t.Errorf("FindWith = %v, %v; want home never to be a workspace", found, err)
	}
}

func TestSamePath(t *testing.T) {
	if !samePath("/a/b", "/a/b") || samePath("/a/b", "/a/c") {
		t.Error("samePath is wrong for plain paths")
	}
}
