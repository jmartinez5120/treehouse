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
  deckhand [-C dir]                 open the TUI for the repository containing dir (default: .)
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
		case "version", "--version", "-v":
			fmt.Println("deckhand", version)
			return
		case "help", "--help", "-h":
			fmt.Print(usage)
			return
		}
	}
	fs := flag.NewFlagSet("deckhand", flag.ExitOnError)
	dir := fs.String("C", ".", "repository directory")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(os.Args[1:])
	run(*dir)
}

func run(dir string) {
	abs, _ := filepath.Abs(dir)
	repo, err := git.Discover(abs)
	if err != nil {
		fail(err)
	}
	cfg, err := config.Load(repo.Root)
	if err != nil {
		fail(fmt.Errorf("config: %w", err))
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
