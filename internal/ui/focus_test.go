package ui

import (
	"os"
	"path/filepath"
	"testing"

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
