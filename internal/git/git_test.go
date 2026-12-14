package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParseStatus(t *testing.T) {
	out := `# branch.oid 8f3c2a1aaaa
# branch.head feat/x
# branch.upstream origin/feat/x
# branch.ab +3 -1
1 .M N... 100644 100644 100644 abc abc src/auth/pkce.ts
1 A. N... 000000 100644 100644 000 abc new file.ts
2 R. N... 100644 100644 100644 abc abc R100 b.ts	a.ts
u UU N... 100644 100644 100644 100644 a b c pkg.json
? migrations/0042.sql`
	s := ParseStatus(out)
	if s.Head != "feat/x" || s.Ahead != 3 || s.Behind != 1 || s.Upstream != "origin/feat/x" {
		t.Fatalf("branch fields: %+v", s)
	}
	want := []FileStatus{{"M", "src/auth/pkce.ts"}, {"A", "new file.ts"}, {"R", "b.ts"}, {"U", "pkg.json"}, {"?", "migrations/0042.sql"}}
	if len(s.Files) != len(want) {
		t.Fatalf("files: %+v", s.Files)
	}
	for i := range want {
		if s.Files[i] != want[i] {
			t.Errorf("file %d = %+v want %+v", i, s.Files[i], want[i])
		}
	}
}

func TestParseWorktrees(t *testing.T) {
	out := "worktree /r\nHEAD aaa\nbranch refs/heads/main\n\nworktree /w/x\nHEAD bbb\ndetached\n"
	w := ParseWorktrees(out)
	if len(w) != 2 || w[0].Branch != "main" || !w[1].Detached {
		t.Fatalf("%+v", w)
	}
}

func sh(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestPredictConflictAndWorktrees(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	os.MkdirAll(root, 0o755)
	sh(t, root, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\n"), 0o644)
	sh(t, root, "add", ".")
	sh(t, root, "commit", "-qm", "init")

	r, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "wt")
	if err := r.AddWorktree(wt, "feat/x", "main"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("two\n"), 0o644)
	sh(t, wt, "commit", "-qam", "two")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("three\n"), 0o644)
	sh(t, root, "commit", "-qam", "three")

	c, err := PredictConflict(root, "main", "feat/x")
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || len(c.Files) != 1 || c.Files[0].Path != "a.txt" || c.Files[0].Hunks != 1 {
		t.Fatalf("conflict = %+v", c)
	}
	if a, b := AheadBehind(root, "main", "feat/x"); a != 1 || b != 1 {
		t.Fatalf("ahead/behind %d/%d", a, b)
	}
	ws, _ := r.Worktrees()
	if len(ws) != 2 || ws[1].Branch != "feat/x" {
		t.Fatalf("worktrees %+v", ws)
	}
}

func TestValidBranchNameWithoutRepo(t *testing.T) {
	r := Repo{Root: "/nonexistent/deckhand-test"}
	for name, want := range map[string]bool{
		"feat/refund-webhooks": true,
		"fix/a-b_c.1":          true,
		"bad..name":            false,
		"has space":            false,
		"ends.lock":            false,
		"@{-1}":                false,
		"":                     false,
	} {
		if got := r.ValidBranchName(name); got != want {
			t.Errorf("ValidBranchName(%q) = %v, want %v", name, got, want)
		}
	}
}
