package git

import (
	"os"
	"path/filepath"
	"testing"
)

// A branch squash-merged into main leaves no trace in git but the squash
// commit's message, which lists the commits it folds in.
func TestLandedSeesSquashMerges(t *testing.T) {
	dir := t.TempDir()
	sh(t, dir, "init", "-q", "-b", "main")
	sh(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	sh(t, dir, "checkout", "-q", "-b", "feat")
	for i, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
		sh(t, dir, "add", f)
		sh(t, dir, "commit", "-q", "-m", []string{"feat(api): add the a endpoint", "feat(api): add the b endpoint"}[i])
	}
	sh(t, dir, "checkout", "-q", "main")
	if Landed(dir, "main", "feat") {
		t.Fatal("unmerged work counted as landed")
	}

	// A squash merge that names only one of the two commits: not landed.
	sh(t, dir, "merge", "-q", "--squash", "feat")
	sh(t, dir, "commit", "-q", "-m", "API endpoints (#1)\n\n* feat(api): add the a endpoint")
	if Landed(dir, "main", "feat") {
		t.Fatal("a squash merge missing a commit counted as landed")
	}

	// Naming both: landed.
	sh(t, dir, "commit", "-q", "--amend", "-m", "API endpoints (#1)\n\n* feat(api): add the a endpoint\n* feat(api): add the b endpoint")
	if !Landed(dir, "main", "feat") {
		t.Fatal("a squash-merged branch not seen as landed")
	}

	// A branch with nothing of its own has nothing to lose.
	sh(t, dir, "branch", "empty", "main")
	if !Landed(dir, "main", "empty") {
		t.Fatal("an empty branch not seen as landed")
	}
}
