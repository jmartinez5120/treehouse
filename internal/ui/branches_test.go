package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmartinez5120/treehouse/internal/agent"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/git"
)

func gitAt(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// An agent in feat/api splits work onto feat/api-tests, switches back, and
// adds a sub-worktree for a subagent. The Bridge, Agents and PRs show it.
func TestAgentBranchesAreTracked(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	root := gitInit(t)
	repo, err := git.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	r := m.addRepo(repo, true)
	wt := filepath.Join(root, "..", filepath.Base(root)+"-api")
	gitAt(t, root, "worktree", "add", "-q", "-b", "feat/api", wt)
	wt, _ = filepath.EvalSymlinks(wt)
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))

	// The agent's session in the worktree.
	m.ingest(event.Event{TS: time.Now(), Kind: event.Session, State: event.StateStart, Provider: "claude-code", Session: "s9", Cwd: wt, Detail: "session started"}, nil)
	bash := func(cmd string) {
		m.ingest(event.Event{TS: time.Now(), Kind: event.Bash, Tool: "Bash", Provider: "claude-code", Session: "s9", Cwd: wt, Detail: cmd}, nil)
	}
	gitAt(t, wt, "checkout", "-q", "-b", "feat/api-tests")
	bash("git checkout -b feat/api-tests")
	gitAt(t, wt, "commit", "-q", "--allow-empty", "-m", "tests")
	gitAt(t, wt, "checkout", "-q", "feat/api")
	sub := filepath.Join(wt, ".claude", "worktrees", "helper")
	gitAt(t, wt, "worktree", "add", "-q", "-b", "agent/helper", sub)
	bash("git worktree add -b agent/helper .claude/worktrees/helper")
	sub, _ = filepath.EvalSymlinks(sub)

	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	w := m.wtByPath(wt)
	if w == nil || len(w.Side) == 0 {
		t.Fatalf("no side branches on %s: %+v", wt, w)
	}
	var tests *SideBranch
	for i := range w.Side {
		if w.Side[i].Name == "feat/api-tests" {
			tests = &w.Side[i]
		}
	}
	if tests == nil || tests.By != "claude-code" || tests.Ahead != 1 || tests.Upstream != "" {
		t.Fatalf("feat/api-tests = %+v (side %+v)", tests, w.Side)
	}
	if c := m.wtByPath(sub); c == nil || c.Parent != wt {
		t.Fatalf("sub-worktree parent = %+v", c)
	}
	// Bridge: the lane's ⑂ line, the child right under its parent, the Git pane block.
	for i, l := range m.lanes() {
		if l.Path == wt {
			m.sel = i
			if nx := m.lanes(); i+1 >= len(nx) || nx[i+1].Path != sub {
				t.Error("the sub-worktree is not listed under its parent")
			}
		}
	}
	out := checkFrame(t, m, "bridge")
	for _, want := range []string{"⑂ feat/api-tests ↑1 local", "BRANCHES FROM THIS WORKTREE", "claude "} {
		if !strings.Contains(out, want) {
			t.Errorf("Bridge is missing %q", want)
		}
	}
	nested := false
	for _, l := range strings.Split(out, "\n") {
		nested = nested || strings.Contains(l, "└─ ") && strings.Contains(l, "agent/helper")
	}
	if !nested {
		t.Error("the sub-worktree is not drawn nested under its parent")
	}
	if s := m.sessions["claude-code:s9"]; s == nil || !strings.Contains(logText(s), "⑂ new branch feat/api-tests") {
		t.Error("the agent's log does not record the new branch")
	}
	// Agents: "on feat/api · ⑂ feat/api-tests …".
	m.scr = scrAgents
	if out := checkFrame(t, m, "agents"); !strings.Contains(out, "on feat/api · ⑂ feat/api-tests") {
		t.Error("Agents pane does not show the agent's branches")
	}
	// PRs: a PR on the side branch names its origin and author.
	r.gh.PRs = append(r.gh.PRs, gh.PR{Number: 77, Title: "API tests", Branch: "feat/api-tests", State: "OPEN", Author: "someone", Updated: time.Now(), Root: root})
	m.scr = scrPRs
	m.prShowAll = false
	out = checkFrame(t, m, "prs")
	if !strings.Contains(out, "⑂ feat/api-tests ← feat/api") || !strings.Contains(out, "claude-code") {
		t.Error("PRs screen does not trace the branch to its worktree")
	}
	// The lane summary now shows the PR instead of "local".
	m.scr = scrBridge
	if out := checkFrame(t, m, "bridge pr"); !strings.Contains(out, "⑂ feat/api-tests #77") {
		t.Error("lane does not show the side branch's PR")
	}
	// A person switches while the agent is live: seen, never credited to it.
	gitAt(t, wt, "switch", "-q", "-c", "hotfix/typo")
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	gitAt(t, wt, "switch", "-q", "feat/api")
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	for _, b := range m.wtByPath(wt).Side {
		switch b.Name {
		case "hotfix/typo":
			if b.By != "" {
				t.Errorf("a person's switch was credited to %q", b.By)
			}
		case "feat/api-tests":
			// Switched to again later (a reflog entry with no author): still the agent's.
			if b.By != "claude-code" {
				t.Errorf("feat/api-tests lost its author: %q", b.By)
			}
		}
	}
	// Records survive a restart.
	if recs := m.st.Made[wt]; len(recs) < 2 {
		t.Errorf("persisted records = %+v", recs)
	}
}

func logText(s *Session) string {
	var b strings.Builder
	for _, e := range s.Log {
		b.WriteString(e.Detail + "\n")
	}
	return b.String()
}

// Claude Code puts a subagent's worktree under the MAIN checkout's
// .claude/worktrees even when the spawning session ran in another worktree.
// The subagent's meta.json names the real parent; it beats folder nesting.
func TestSubagentWorktreeNestsUnderSpawningSession(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := gitInit(t)
	repo, err := git.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	r := m.addRepo(repo, true)
	android := filepath.Join(root, "..", filepath.Base(root)+"-android")
	gitAt(t, root, "worktree", "add", "-q", "-b", "feature/android", android)
	android, _ = filepath.EvalSymlinks(android)
	sub := filepath.Join(root, ".claude", "worktrees", "agent-abc")
	gitAt(t, root, "worktree", "add", "-q", "-b", "worktree-agent-abc", sub)
	sub, _ = filepath.EvalSymlinks(sub)

	// Without a record, folder nesting puts it under main.
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	if c := m.wtByPath(sub); c == nil || c.Parent != root {
		t.Fatalf("without a record, parent = %+v; want %s", c, root)
	}

	// The session ran in a folder inside the android worktree.
	dir := filepath.Join(home, ".claude", "projects", agent.ClaudeProjectKey(filepath.Join(android, "app")), "sess1", "subagents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"agentType":"general-purpose","spawnedWithWorktree":true,"worktreePath":"` + sub + `","worktreeBranch":"worktree-agent-abc"}`
	if err := os.WriteFile(filepath.Join(dir, "agent-abc.meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	if c := m.wtByPath(sub); c == nil || c.Parent != android {
		t.Fatalf("parent = %+v; want the spawning worktree %s", c, android)
	}
	for i, l := range m.lanes() {
		if l.Path == android {
			if nx := m.lanes(); i+1 >= len(nx) || nx[i+1].Path != sub {
				t.Error("the subagent's worktree is not listed under the worktree that spawned it")
			}
		}
	}
}
