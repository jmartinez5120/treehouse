package git

import (
	"os/exec"
	"path/filepath"
	"reflect"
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
		got := ParseCreates(cmd, "")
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

// How agents really write it: paths in variables, a quoted --reason, the
// command far below the first line, a cd before it.
func TestParseCreatesReadsShell(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	cases := map[string][]Created{
		"M=/w/studio; R=/w/testflight; cd $M\ngit fetch -q origin; git worktree add -q --lock --reason \"TestFlight build in progress (session f2); do not remove\" --detach $R 812cd1e1 && cd $R && git log -1": {{Worktree: "/w/testflight"}},
		"W=/tmp/s/gate; git worktree add -q --detach $W origin/main && cd $W":      {{Worktree: "/tmp/s/gate"}},
		"S=/tmp/s\ngit worktree add -b \"feat/$N\" \"${S}/wt\"":                    {{Worktree: "/tmp/s/wt"}}, // $N is not known
		"N=x; git worktree add -b feat/$N ../$N":                                   {{Branch: "feat/x", Worktree: "/w/x"}},
		"cd /else && git worktree add wt":                                          {{Worktree: "/else/wt"}},
		"(cd /else && ls); git worktree add wt":                                    {{Worktree: "/w/api/wt"}},
		"git -C /r worktree add ../wt main 2>&1 | tail -3":                         {{Worktree: "/wt"}},
		"git worktree add ~/wt/a && git worktree add $HOME/wt/b":                   {{Worktree: "/home/me/wt/a"}, {Worktree: "/home/me/wt/b"}},
		"git worktree add \"$(pwd)/wt\"":                                           {{Worktree: "/w/api/wt"}},
		"git worktree add $(mktemp -d)/wt":                                         nil, // unknown: no guess
		"cd \"$(mktemp -d)\" && git worktree add wt":                               nil,
		"for n in a b; do git worktree add /w/$n; done":                            nil,
		"echo 'git worktree add /w/no'; # git worktree add /w/no":                  nil,
		"cat > x.sh <<'EOF'\ngit worktree add /w/no\nEOF\ngit worktree add /w/yes": {{Worktree: "/w/yes"}},
		"bash -lc 'git worktree add /w/in'":                                        {{Worktree: "/w/in"}},
		"if true; then FOO=1 git worktree add \\\n  -b y /w/y; fi":                 {{Branch: "y", Worktree: "/w/y"}},
		"git worktree add 'unterminated":                                           nil,
	}
	for cmd, want := range cases {
		if got := ParseCreates(cmd, "/w/api"); !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %+v\nwant %+v", cmd, got, want)
		}
	}
}

func FuzzParseCreates(f *testing.F) {
	f.Add("A=1; (cd $A && git worktree add \"${A}\" $(x `y`)) <<E\nE\n")
	f.Fuzz(func(t *testing.T, s string) { ParseCreates(s, "/w") }) // must end, never panic
}
