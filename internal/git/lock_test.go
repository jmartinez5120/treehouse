package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLockedBy(t *testing.T) {
	out := strings.Join([]string{
		"worktree /a", "HEAD 1", "branch refs/heads/a", `locked "{\"owner\":\"supacode\",\"version\":\"0.10.8\"}"`, "",
		"worktree /b", "HEAD 1", "branch refs/heads/b", "locked on a USB drive", "",
		"worktree /c", "HEAD 1", "branch refs/heads/c", "locked", "",
		"worktree /d", "HEAD 1", "branch refs/heads/d", "",
	}, "\n")
	want := []string{"locked by supacode", "locked: on a USB drive", "locked", ""}
	wts := ParseWorktrees(out)
	if len(wts) != len(want) {
		t.Fatalf("%d worktrees, want %d", len(wts), len(want))
	}
	for i, w := range wts {
		if got := w.LockNote(); got != want[i] {
			t.Errorf("%s: %q, want %q", w.Path, got, want[i])
		}
	}
}

// git refuses to remove a locked worktree with a single --force.
func TestRemoveLockedWorktree(t *testing.T) {
	dir := t.TempDir()
	root, wt := filepath.Join(dir, "r"), filepath.Join(dir, "wt")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	sh(t, root, "init", "-q", "-b", "main")
	sh(t, root, "commit", "-q", "--allow-empty", "-m", "init")
	sh(t, root, "worktree", "add", "-q", "-b", "x", wt)
	sh(t, root, "worktree", "lock", "--reason", "busy", wt)
	r := Repo{Root: root}

	err := r.RemoveWorktree(wt, "x", true, false)
	if err == nil || !strings.HasPrefix(err.Error(), "not deleted: ") || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("a lock must hold unless overridden, reason first: %v", err)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatal("the locked worktree is gone")
	}
	if err := r.RemoveWorktree(wt, "x", true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the worktree is still on disk")
	}
}

// A branch git will not delete is reported, never claimed as gone.
func TestRemoveWorktreeSaysWhenTheBranchStays(t *testing.T) {
	dir := t.TempDir()
	root, wt := filepath.Join(dir, "r"), filepath.Join(dir, "wt")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	sh(t, root, "init", "-q", "-b", "main")
	sh(t, root, "commit", "-q", "--allow-empty", "-m", "init")
	sh(t, root, "worktree", "add", "-q", "--detach", wt)
	r := Repo{Root: root}
	if at := WorktreeAdded(wt); time.Since(at) > time.Minute {
		t.Errorf("added at %v", at)
	}
	if at := WorktreeAdded(root); !at.IsZero() {
		t.Errorf("the main checkout was never added: %v", at)
	}
	// main is checked out in root, so git refuses.
	if err := r.RemoveWorktree(wt, "main", true, false); err == nil || !strings.Contains(err.Error(), "branch main stays") {
		t.Fatalf("err = %v", err)
	}
	// Already gone is what was asked for.
	sh(t, root, "worktree", "add", "-q", "--detach", wt)
	if err := r.RemoveWorktree(wt, "nope", true, false); err != nil {
		t.Fatal(err)
	}
}
