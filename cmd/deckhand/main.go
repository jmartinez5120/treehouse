// deckhand: one place to create git worktrees, run AI coding agents in them,
// and watch git, GitHub PRs, conflicts and CI for all of them at once.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/git"
	"deckhand/internal/hook"
	"deckhand/internal/server"
	"deckhand/internal/ui"
)

var version = "0.1.0"

const usage = `deckhand — manage AI coding agents across git worktrees

usage:
  deckhand [-C dir]                 open the TUI on every onboarded repository; started
                                    inside a repository (or -C dir), it onboards that one too
  deckhand add <dir>...             onboard repositories (any folder inside one)
  deckhand remove <dir>...          stop watching repositories (nothing on disk is touched)
  deckhand repos                    list onboarded repositories
  deckhand hook                     Claude Code hook entry point (reads the hook JSON on stdin)
  deckhand codex-notify <json>      Codex notify entry point
  deckhand install-hooks [--global | <worktree>]
                                    write deckhand's Claude Code hooks into a worktree's
                                    .claude/settings.local.json (default: .) or ~/.claude/settings.json
  deckhand emit                     forward NDJSON events from stdin to the running TUI
  deckhand version

files:
  ~/.config/deckhand/config.toml    settings (per-repo overrides: <repo>/.deckhand.toml)
  ~/.deckhand/deckhand.sock         event socket
  ~/.deckhand/events.ndjson         event history
  ~/.deckhand/state.json            sessions deckhand started
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			hook.RunClaude(os.Stdin, os.Stdout)
			return
		case "codex-notify":
			if len(os.Args) > 2 {
				hook.RunCodexNotify(os.Args[len(os.Args)-1])
			}
			return
		case "install-hooks":
			installHooks(os.Args[2:])
			return
		case "emit":
			if err := hook.Emit(os.Stdin); err != nil {
				fail(err)
			}
			return
		case "add", "remove", "repos":
			manageRepos(os.Args[1], os.Args[2:])
			return
		case "version", "--version", "-v":
			fmt.Println("deckhand", version)
			return
		case "help", "--help", "-h":
			fmt.Print(usage)
			return
		}
	}
	fs := flag.NewFlagSet("deckhand", flag.ExitOnError)
	dir := fs.String("C", "", "repository directory")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(os.Args[1:])
	run(*dir)
}

func run(dir string) {
	// The global settings only: each repository adds its own .deckhand.toml.
	cfg, err := config.Load("")
	if err != nil {
		fail(fmt.Errorf("config: %w", err))
	}
	// Started inside a repository (or pointed at one with -C), deckhand
	// onboards it. Started anywhere else, it opens the onboarded ones.
	var repo *git.Repo
	explicit := dir != ""
	if dir == "" {
		dir = "."
	}
	abs, _ := filepath.Abs(dir)
	if r, err := git.Discover(abs); err == nil {
		repo = &r
		if cfg.AddRepo(r.Root) {
			if err := config.Save(cfg); err != nil {
				fmt.Fprintln(os.Stderr, "warning: could not save the repository list:", err)
			}
		}
	} else if explicit {
		fail(err)
	}
	srv, err := server.Listen(event.SocketPath())
	if errors.Is(err, server.ErrRunning) {
		fail(fmt.Errorf("%w (socket %s)", err, event.SocketPath()))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: event socket unavailable:", err)
		srv = nil
	}
	if srv != nil {
		defer srv.Close()
	}
	m := ui.New(ui.Options{Repo: repo, Config: cfg, Server: srv})
	// Mouse: clicks and the wheel. Hold Option (iTerm2) or fn (Terminal.app)
	// while dragging to select text natively.
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err = p.Run()
	m.Shutdown()
	if err != nil {
		fail(err)
	}
}

// manageRepos runs deckhand add | remove | repos.
func manageRepos(cmd string, args []string) {
	cfg, err := config.Load("")
	if err != nil {
		fail(fmt.Errorf("config: %w", err))
	}
	changed := false
	switch cmd {
	case "add":
		if len(args) == 0 {
			args = []string{"."}
		}
		for _, a := range args {
			abs, _ := filepath.Abs(config.ExpandHome(a))
			r, err := git.Discover(abs)
			if err != nil {
				fail(err)
			}
			if cfg.AddRepo(r.Root) {
				changed = true
				fmt.Println("onboarded", config.Tilde(r.Root))
			} else {
				fmt.Println("already onboarded:", config.Tilde(r.Root))
			}
		}
	case "remove":
		if len(args) == 0 {
			fail(errors.New("usage: deckhand remove <dir>..."))
		}
		for _, a := range args {
			abs, _ := filepath.Abs(config.ExpandHome(a))
			root := abs
			if r, err := git.Discover(abs); err == nil {
				root = r.Root
			}
			if cfg.RemoveRepo(root) {
				changed = true
				fmt.Println("removed", config.Tilde(root), "(nothing on disk was touched)")
			} else {
				fmt.Println("not onboarded:", config.Tilde(root))
			}
		}
	case "repos":
		if len(cfg.Repos) == 0 {
			fmt.Println("no repositories onboarded · deckhand add <dir>, or run deckhand inside one")
		}
		for _, r := range cfg.Repos {
			mark := "✓"
			if _, err := os.Stat(config.ExpandHome(r)); err != nil {
				mark = "✗ missing"
			}
			fmt.Println(mark, r)
		}
	}
	if changed {
		if err := config.Save(cfg); err != nil {
			fail(err)
		}
	}
}

func installHooks(args []string) {
	if len(args) > 0 && args[0] == "--global" {
		p := hook.GlobalSettingsPath()
		if err := hook.Install(p); err != nil {
			fail(err)
		}
		fmt.Println("deckhand hooks installed in", p)
		fmt.Println("Every Claude Code session now reports to deckhand while it runs; with deckhand closed the hooks do nothing.")
		return
	}
	target := "."
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		target = args[0]
	}
	abs, _ := filepath.Abs(target)
	if err := hook.InstallWorktree(abs); err != nil {
		fail(err)
	}
	fmt.Println("deckhand hooks installed in", filepath.Join(abs, ".claude", "settings.local.json"))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "deckhand:", err)
	os.Exit(1)
}
