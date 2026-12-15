package git

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestParseCreates(t *testing.T) {
	cases := map[string][]Created{
		"git checkout -b feat/a":                            {{Branch: "feat/a", Checkout: true}},
		"cd x && git switch -c 'feat/b' && go test ./...":   {{Branch: "feat/b", Checkout: true}},
		"git -C /w/r checkout --quiet -b fix/c origin/main": {{Branch: "fix/c", Checkout: true}},
		"git branch spike/d":                                {{Branch: "spike/d"}},
		"git branch -D old; git branch --list":              nil,
		"git worktree add -b agent/e ../wt/e main":          {{Branch: "agent/e", Worktree: "../wt/e"}},
		"git worktree add .claude/worktrees/x && echo ok":   {{Worktree: ".claude/worktrees/x"}},
		"git checkout main":                                 nil,
		"echo git":                                          nil,
	}
	for cmd, want := range cases {
		got := ParseCreates(cmd)
		if len(got) != len(want) {
			t.Errorf("%q: got %+v, want %+v", cmd, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: got %+v, want %+v", cmd, got[i], want[i])
			}
		}
	}
}

func TestHeadMovesPerWorktree(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	run := func(d string, args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		c.Dir = d
		if out, err := c.CombinedOutput(); err != nil {
			t.Skipf("git: %v %s", err, out)
		}
	}
	run(dir, "init", "-q", "-b", "main")
	run(dir, "commit", "-q", "--allow-empty", "-m", "init")
	wt := filepath.Join(dir, "wt")
	run(dir, "worktree", "add", "-q", "-b", "feat/x", wt)
	run(wt, "checkout", "-q", "-b", "feat/x-tests")
	run(wt, "checkout", "-q", "feat/x")
	moves := HeadMoves(wt, time.Now().Add(-time.Hour), 50)
	if len(moves) != 2 || moves[0].To != "feat/x-tests" || moves[1].To != "feat/x" {
		t.Fatalf("moves in the worktree = %+v", moves)
	}
	if m := HeadMoves(dir, time.Now().Add(-time.Hour), 50); len(m) != 0 {
		t.Errorf("the main checkout sees the worktree's switches: %+v", m)
	}
	infos := BranchInfos(dir)
	if _, ok := infos["feat/x-tests"]; !ok {
		t.Errorf("BranchInfos = %v", infos)
	}
}
