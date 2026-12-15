package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"onet/internal/config"
	"onet/internal/git"
	"onet/internal/hook"
)

// One Tree was called deckhand. migrate moves an existing install over once:
// its folders, the hooks it wrote, and the tmux session its agents run in.
// Files inside repositories (.deckhand.toml, .deckhand/setup.sh) are left
// alone and still read; they may be committed.

const legacy = "deckhand"

func migrate(extra string) (notes []string) {
	h, _ := os.UserHomeDir()
	move := func(from, to string) {
		if _, err := os.Stat(from); err != nil {
			return
		}
		if _, err := os.Stat(to); err == nil {
			return // already there: never overwrite
		}
		_ = os.MkdirAll(filepath.Dir(to), 0o755)
		_ = os.Remove(filepath.Join(from, legacy+".sock")) // a dead socket
		if os.Rename(from, to) == nil {
			notes = append(notes, "moved "+config.Tilde(from)+" → "+config.Tilde(to))
		}
	}
	if os.Getenv("ONET_HOME") == "" {
		move(filepath.Join(h, "."+legacy), filepath.Join(h, ".onet"))
	}
	if os.Getenv("ONET_CONFIG") == "" {
		base := filepath.Join(h, ".config")
		if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
			base = x
		}
		move(filepath.Join(base, legacy), filepath.Join(base, "onet"))
	}

	// Read the settings only now: they may just have moved.
	cfg, _ := config.Load("")
	// Hooks: Install replaces deckhand's entries with onet's.
	hasOld := func(p string) bool {
		b, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		return strings.Contains(string(b), legacy+" hook") || strings.Contains(string(b), legacy+"' hook")
	}
	if g := filepath.Join(h, ".claude", "settings.json"); hasOld(g) {
		if hook.Install(g) == nil {
			notes = append(notes, "updated the global Claude Code hooks")
		}
	}
	roots := cfg.RepoRoots()
	if extra != "" {
		roots = append(roots, extra)
	}
	n := 0
	for _, root := range roots {
		r, err := git.Discover(root)
		if err != nil {
			continue
		}
		wts, _ := r.Worktrees()
		for _, w := range wts {
			if hasOld(filepath.Join(w.Path, ".claude", "settings.local.json")) && hook.InstallWorktree(w.Path) == nil {
				n++
			}
		}
	}
	if n > 0 {
		notes = append(notes, "updated the Claude Code hooks in "+plural(n, "worktree"))
	}

	// Agents started before the rename live in tmux session "deckhand".
	if _, err := exec.LookPath("tmux"); err == nil {
		if exec.Command("tmux", "has-session", "-t", "="+legacy).Run() == nil &&
			exec.Command("tmux", "has-session", "-t", "=onet").Run() != nil &&
			exec.Command("tmux", "rename-session", "-t", "="+legacy, "onet").Run() == nil {
			notes = append(notes, "renamed tmux session "+legacy+" → onet")
		}
	}
	return notes
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}
