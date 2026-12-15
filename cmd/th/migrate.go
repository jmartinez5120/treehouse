package main

import (
	"fmt"
	"github.com/jmartinez5120/treehouse/internal/env"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/hook"
)

// Treehouse was called One Tree (command onet) and, before that, deckhand.
// migrate moves an existing install over once: its folders, the hooks it
// wrote, and the tmux session its agents run in. Files inside repositories
// (.onet.toml, .onet/setup.sh, and deckhand's) are left alone and still read;
// they may be committed.

// legacy are the earlier names, newest first.
var legacy = []string{"onet", "deckhand"}

const name = "th"

func migrate(extra string) (notes []string) {
	h, _ := os.UserHomeDir()
	move := func(from, to string) bool {
		if _, err := os.Stat(from); err != nil {
			return false
		}
		if _, err := os.Stat(to); err == nil {
			return false // already there: never overwrite
		}
		_ = os.MkdirAll(filepath.Dir(to), 0o755)
		for _, old := range legacy {
			_ = os.Remove(filepath.Join(from, old+".sock")) // a dead socket
		}
		if os.Rename(from, to) == nil {
			notes = append(notes, "moved "+config.Tilde(from)+" → "+config.Tilde(to))
			return true
		}
		return false
	}
	// The newest old folder wins; an older one is left for you to delete.
	if env.Get("HOME") == "" {
		for _, old := range legacy {
			if move(filepath.Join(h, "."+old), filepath.Join(h, "."+name)) {
				break
			}
		}
	}
	if env.Get("CONFIG") == "" {
		base := filepath.Join(h, ".config")
		if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
			base = x
		}
		for _, old := range legacy {
			if move(filepath.Join(base, old), filepath.Join(base, name)) {
				break
			}
		}
	}

	// Read the settings only now: they may just have moved.
	cfg, _ := config.Load("")
	// Hooks: Install replaces the old names' entries with th's.
	hasOld := func(p string) bool {
		b, err := os.ReadFile(p)
		if err != nil {
			return false
		}
		for _, old := range legacy {
			if strings.Contains(string(b), "/"+old+" hook") || strings.Contains(string(b), "/"+old+"' hook") || strings.Contains(string(b), `"`+old+` hook"`) {
				return true
			}
		}
		return false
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

	// Agents started before the rename live in the old tmux session.
	if _, err := exec.LookPath("tmux"); err == nil && exec.Command("tmux", "has-session", "-t", "="+name).Run() != nil {
		for _, old := range legacy {
			if exec.Command("tmux", "has-session", "-t", "="+old).Run() == nil &&
				exec.Command("tmux", "rename-session", "-t", "="+old, name).Run() == nil {
				notes = append(notes, "renamed tmux session "+old+" → "+name)
				break
			}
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
