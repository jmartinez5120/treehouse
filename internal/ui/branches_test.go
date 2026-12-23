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
	if out := checkFrame(t, m, "bridge pr"); !strings.Contains(out, "⑂ feat/api-tests PR #77") {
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

// Deleting a worktree takes its sub-worktrees (and, with D, their branches)
// with it; one deleted outside Treehouse leaves its children marked, not
// filed under the checkout their folder sits in.
func TestDeletingAWorktreeTakesItsSubWorktrees(t *testing.T) {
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
	add := func(name, branch string, in string) string {
		p := filepath.Join(in, name)
		gitAt(t, root, "worktree", "add", "-q", "-b", branch, p)
		p, _ = filepath.EvalSymlinks(p)
		return p
	}
	spawn := func(parent, sub, id string) {
		dir := filepath.Join(home, ".claude", "projects", agent.ClaudeProjectKey(parent), "sess-"+id, "subagents")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		meta := `{"spawnedWithWorktree":true,"worktreePath":"` + sub + `"}`
		if err := os.WriteFile(filepath.Join(dir, "agent-"+id+".meta.json"), []byte(meta), 0o644); err != nil {
			t.Fatal(err)
		}
		// The session's transcript names its folder exactly.
		line := `{"type":"user","cwd":"` + parent + `","sessionId":"sess-` + id + `"}` + "\n"
		if err := os.WriteFile(filepath.Dir(filepath.Dir(dir))+"/sess-"+id+".jsonl", []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Dir(root)
	android := add(filepath.Base(root)+"-android", "feature/android", outside)
	subA := add(filepath.Join(".claude", "worktrees", "agent-a"), "worktree-agent-a", root)
	subB := add(filepath.Join(".claude", "worktrees", "agent-b"), "worktree-agent-b", root)
	spawn(android, subA, "a")
	spawn(android, subB, "b")
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	if got := m.descendants(android); len(got) != 2 {
		t.Fatalf("sub-worktrees of android: %d, want 2", len(got))
	}

	// The confirmation names them.
	m.confirmDelete(android, "feature/android", true, "")
	out := checkFrame(t, m, "delete with sub-worktrees")
	for _, want := range []string{"Its 2 sub-worktrees go with it (their branches too)", "worktree-agent-a · nothing to lose", "worktree-agent-b · nothing to lose"} {
		if !strings.Contains(out, want) {
			t.Errorf("confirmation is missing %q", want)
		}
	}
	m.ov = nil

	// Deleting android outside Treehouse: its children are orphans, not
	// main's sub-worktrees.
	gitAt(t, root, "worktree", "remove", "--force", android)
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	for _, p := range []string{subA, subB} {
		c := m.wtByPath(p)
		if c == nil || c.Parent != "" || !c.Orphan {
			t.Fatalf("orphan %s: %+v", p, c)
		}
	}
	if out := checkFrame(t, m, "orphans"); !strings.Contains(out, "its parent worktree was deleted") {
		t.Error("orphans are not marked on the Bridge")
	}

	// Through Treehouse, with D: the sub-worktree and its branch go too.
	android = add(filepath.Base(root)+"-android2", "feature/android2", outside)
	spawn(android, subA, "a")
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	if c := m.wtByPath(subA); c == nil || c.Parent != android {
		t.Fatalf("subA not under the new android: %+v", c)
	}
	msg := m.removeWorktreeAnd(android, "feature/android2", true, false)()
	if d, ok := msg.(doneMsg); !ok || d.err != nil || !strings.Contains(d.text, "and 1 sub-worktree") {
		t.Fatalf("delete: %+v", msg)
	}
	for _, p := range []string{android, subA} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s still on disk", p)
		}
	}
	branches := strings.Join(repo.Branches(), " ")
	if strings.Contains(branches, "worktree-agent-a") || strings.Contains(branches, "feature/android2") {
		t.Errorf("branches left behind: %s", branches)
	}
	if !strings.Contains(branches, "worktree-agent-b") {
		t.Error("an unrelated sub-worktree's branch was deleted")
	}
}

// Another tool (Supacode) can lock a worktree. The confirmation says so and a
// yes deletes it; a removal nobody confirmed leaves it, its agent and state alone.
func TestDeletingALockedWorktree(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	t.Setenv("HOME", t.TempDir())
	root := gitInit(t)
	repo, err := git.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	r := m.addRepo(repo, true)
	p := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-locked")
	gitAt(t, root, "worktree", "add", "-q", "-b", "feature/locked", p)
	p, _ = filepath.EvalSymlinks(p)
	gitAt(t, root, "worktree", "lock", "--reason", `{"owner":"supacode"}`, p)
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	m.st.Launches[p] = &Launch{Provider: "claude-code", Branch: "feature/locked"}

	if cmd := m.removeWorktreeAnd(p, "feature/locked", true, false); cmd != nil {
		t.Fatal("an unconfirmed removal went ahead on a locked worktree")
	}
	if !strings.Contains(m.flash, "locked by supacode") || m.st.Launches[p] == nil {
		t.Fatalf("flash %q, launch %v", m.flash, m.st.Launches[p])
	}

	m.confirmDelete(p, "feature/locked", true, m.deleteRisk(m.wtByPath(p)))
	if out := checkFrame(t, m, "delete a locked worktree"); !strings.Contains(out, "locked by supacode") {
		t.Error("the confirmation does not mention the lock")
	}
	if d, ok := m.ov.onYes(m)().(doneMsg); !ok || d.err != nil {
		t.Fatalf("delete: %+v", d)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("the locked worktree is still on disk")
	}
}

// An agent keeps the path in a variable and adds a detached worktree outside
// its own. Deleting the agent's worktree takes that one too, with d or D.
func TestDeletingTakesDetachedWorktreesAgentsAdded(t *testing.T) {
	for _, withBranch := range []bool{false, true} {
		m := fixture(t)
		m.w, m.h = 184, 45
		t.Setenv("HOME", t.TempDir())
		root := gitInit(t)
		repo, err := git.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		r := m.addRepo(repo, true)
		studio, gate, mine := root+"-studio", root+"-gate", root+"-mine"
		gitAt(t, root, "worktree", "add", "-q", "-b", "feat/studio", studio)
		gitAt(t, root, "worktree", "add", "-q", "--detach", mine)
		old := time.Now().Add(-3 * time.Hour)
		if err := os.Chtimes(filepath.Join(root, ".git", "worktrees", filepath.Base(mine), "commondir"), old, old); err != nil {
			t.Fatal(err)
		}
		poll := func() { m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made)) }
		poll()
		bash := func(cmd string) {
			m.ingest(event.Event{TS: time.Now(), Kind: event.Hook, Hook: "PreToolUse", Tool: "Bash", Provider: "claude-code",
				Session: "s1", Cwd: studio, Creates: git.ParseCreates(cmd, studio)}, nil)
		}
		bash("git fetch\nR=" + gate + "; git worktree add --lock --reason 'a build; keep' --detach $R")
		gitAt(t, root, "worktree", "add", "-q", "--lock", "--reason", "a build; keep", "--detach", gate)
		// This one was there before: git refuses, and it stays the user's own.
		bash("git worktree add --detach " + mine)
		poll()
		if c := m.wtByPath(gate); c == nil || c.Parent != studio {
			t.Fatalf("gate = %+v; want it under %s", c, studio)
		}
		if c := m.wtByPath(mine); c == nil || c.Parent != "" || c.Orphan {
			t.Fatalf("a worktree the agent did not make was filed under it: %+v", c)
		}
		m.confirmDelete(studio, "feat/studio", withBranch, "")
		if out := checkFrame(t, m, "delete"); !strings.Contains(out, filepath.Base(gate)) || !strings.Contains(out, "locked: a build; keep") {
			t.Error("the confirmation does not name the detached worktree and its lock")
		}
		if d, ok := m.ov.onYes(m)().(doneMsg); !ok || d.err != nil {
			t.Fatalf("delete: %+v", d)
		}
		for p, want := range map[string]bool{studio: false, gate: false, mine: true} {
			if _, err := os.Stat(p); (err == nil) != want {
				t.Errorf("withBranch=%v: %s on disk = %v, want %v", withBranch, filepath.Base(p), err == nil, want)
			}
		}
	}
}

// The worktree whose agent added this one is gone: marked, and D removes it
// although it is on no branch.
func TestDetachedOrphanCanBeDeleted(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	t.Setenv("HOME", t.TempDir())
	root := gitInit(t)
	repo, err := git.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	r := m.addRepo(repo, true)
	gate := root + "-gate"
	gitAt(t, root, "worktree", "add", "-q", "--detach", gate)
	m.st.Made[root+"-gone"] = []MadeRec{{Worktree: gate, When: time.Now()}}
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	w := m.wtByPath(gate)
	if w == nil || !w.Orphan || w.Parent != "" {
		t.Fatalf("gate = %+v; want an orphan", w)
	}
	m.openMenu(w)
	out := checkFrame(t, m, "menu")
	if strings.Contains(out, "keeps branch (detached)") {
		t.Error("d promises to keep a branch that does not exist")
	}
	for _, it := range m.ov.menu.items {
		if it.key == "D" {
			it.run(m, "")
			if d, ok := m.ov.onYes(m)().(doneMsg); !ok || d.err != nil {
				t.Fatalf("delete: %+v", d)
			}
			if _, err := os.Stat(gate); err == nil {
				t.Error("still on disk")
			}
			return
		}
	}
	t.Fatal("no D for a detached worktree")
}

// "Remove after merge" asks nobody, so it must not take a sub-worktree that
// has something to lose.
func TestAfterMergeAsksWhenSubWorktreesHaveWork(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45
	t.Setenv("HOME", t.TempDir())
	root := gitInit(t)
	repo, err := git.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	r := m.addRepo(repo, true)
	api, sub := root+"-api", root+"-sub"
	gitAt(t, root, "worktree", "add", "-q", "-b", "feat/api", api)
	gitAt(t, root, "worktree", "add", "-q", "--detach", sub)
	if err := os.WriteFile(filepath.Join(sub, "work.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.st.Made[api] = []MadeRec{{Worktree: sub, When: time.Now()}}
	m.onGit(r, gitSnapshot(r.repo, r.sh.base, m.st.Made))
	m.cfg.Worktrees.AfterMerge = "remove"
	if cmd := m.afterMerge(gh.PR{Number: 5, Branch: "feat/api"}, api); cmd != nil || m.ov == nil {
		t.Fatal("removed without asking")
	}
	if out := checkFrame(t, m, "ask"); !strings.Contains(out, "1 uncommitted file will be lost") {
		t.Error("the question does not say what would be lost")
	}
}
