package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"time"

	"github.com/jmartinez5120/treehouse/internal/term"
)

func TestAgentsInPicksTheWorktreesOwnAgents(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	main := filepath.Join(dir, "repo")
	child := filepath.Join(main, ".claude", "worktrees", "agent-1")
	other := filepath.Join(dir, "repo-other")
	for _, d := range []string{filepath.Join(main, "app"), child, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	all := []term.Agent{
		{Pid: 1, Cwd: main},                       // the worktree itself
		{Pid: 2, Cwd: filepath.Join(main, "app")}, // a folder inside it
		{Pid: 3, Cwd: child},                      // a worktree nested inside: not ours
		{Pid: 4, Cwd: other},                      // a sibling whose name starts the same
		{Pid: 5},                                  // folder unknown
	}
	got := agentsIn(all, main, []string{main, child, other})
	if len(got) != 2 || got[0].Pid != 1 || got[1].Pid != 2 {
		t.Fatalf("agents in %s: %+v", main, got)
	}
	if got := agentsIn(all, child, []string{main, child, other}); len(got) != 1 || got[0].Pid != 3 {
		t.Fatalf("agents in the nested worktree: %+v", got)
	}
}

func TestRankAgentsPutsTheOneYouCanSeeFirst(t *testing.T) {
	now := time.Now()
	hiddenTmux := term.Agent{Pid: 1, Session: "s-tmux", Used: now}            // never used, tmux nobody has open
	oldTab := term.Agent{Pid: 2, Session: "s-old", Used: now.Add(-time.Hour)} // a tab, used an hour ago
	recentTab := term.Agent{Pid: 3, Session: "s-new", Used: now.Add(-time.Minute)}
	visible := func(a term.Agent) bool { return a.Pid != 1 }

	got := rankAgents([]term.Agent{hiddenTmux, oldTab, recentTab}, "", visible)
	if got[0].Pid != 3 || got[1].Pid != 2 || got[2].Pid != 1 {
		t.Fatalf("visible and recent first, hidden tmux last: %+v", got)
	}
	// Among the ones you can see, the lane's own session wins over a newer one…
	got = rankAgents([]term.Agent{recentTab, hiddenTmux, oldTab}, "s-old", visible)
	if got[0].Pid != 2 {
		t.Fatalf("the lane's session first among visible ones: %+v", got)
	}
	// …but never a hidden tmux pane over a tab you can see.
	got = rankAgents([]term.Agent{oldTab, recentTab, hiddenTmux}, "s-tmux", visible)
	if got[0].Pid == 1 {
		t.Fatalf("a hidden pane ranked first: %+v", got)
	}
}

func TestNoTerminalFoundPopup(t *testing.T) {
	m := fixture(t)
	m.w, m.h = 184, 45

	// No agent at all.
	m.Update(noTermMsg{path: "/x", branch: "feat/telemetry"})
	if m.ov == nil {
		t.Fatal("no pop-up when no agent runs")
	}
	out := checkFrame(t, m, "no agent")
	for _, want := range []string{"NO TERMINAL FOUND", "No agent is running in a terminal for feat/telemetry"} {
		if !strings.Contains(out, want) {
			t.Errorf("pop-up is missing %q", want)
		}
	}
	if n := strings.Count(out, "NO TERMINAL FOUND"); n != 1 {
		t.Fatalf("title shown %d times", n)
	}
	if h := popupHeight(out); h == 0 || h > 8 {
		t.Errorf("the pop-up is %d rows tall, want a small one", h)
	}
	m.onKey(keyMsg("esc"))
	if m.ov != nil {
		t.Fatal("esc does not close the pop-up")
	}

	// In tmux nobody has open: say so, give the command, offer to open it.
	m.Update(noTermMsg{path: "/x", branch: "feat/telemetry", no: &term.NotOpen{Agent: term.Agent{TTY: "ttys007"}, Tmux: "th", Where: "tmux th:2"}})
	if m.ov == nil || m.ov.kind != ovConfirm {
		t.Fatal("no confirm pop-up for a hidden tmux session")
	}
	out = checkFrame(t, m, "hidden tmux")
	for _, want := range []string{"NO TERMINAL FOUND", "runs in tmux, window th:2", "tmux attach -t th", "Open it in a new", "yes", "esc  no"} {
		if !strings.Contains(out, want) {
			t.Errorf("pop-up is missing %q", want)
		}
	}
	m.onKey(keyMsg("n"))
	if m.ov != nil {
		t.Fatal("n does not close the pop-up")
	}
}

// popupHeight counts the rows from the pop-up's title to its bottom border.
func popupHeight(frame string) int {
	lines := strings.Split(ansi.Strip(frame), "\n")
	for i, l := range lines {
		j := strings.Index(l, "NO TERMINAL FOUND")
		if j < 0 {
			continue
		}
		col := ansi.StringWidth(l[:j]) - 3 // the box's left corner: "┌─ "
		for k := i + 1; k < len(lines); k++ {
			r := []rune(lines[k])
			if col >= 0 && col < len(r) && r[col] == '└' {
				return k - i + 1
			}
		}
	}
	return 0
}
