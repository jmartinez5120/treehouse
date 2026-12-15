// One Tree: one place to create git worktrees, run AI coding agents in them,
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

	"onet/internal/config"
	"onet/internal/event"
	"onet/internal/git"
	"onet/internal/hook"
	"onet/internal/server"
	"onet/internal/ui"
)

var version = "0.1.0"

const usage = `One Tree — manage AI coding agents across git worktrees

usage:
  onet [-C dir]                 open the TUI on every onboarded repository; started
                                    inside a repository (or -C dir), it onboards that one too
  onet add <dir>...             onboard repositories (any folder inside one)
  onet remove <dir>...          stop watching repositories (nothing on disk is touched)
  onet repos                    list onboarded repositories
  onet hook                     Claude Code hook entry point (reads the hook JSON on stdin)
  onet codex-notify <json>      Codex notify entry point
  onet install-hooks [--global | <worktree>]
                                    write One Tree's Claude Code hooks into a worktree's
                                    .claude/settings.local.json (default: .) or ~/.claude/settings.json
  onet emit                     forward NDJSON events from stdin to the running TUI
  onet version

files:
  ~/.config/onet/config.toml    settings (per-repo overrides: <repo>/.onet.toml)
  ~/.onet/onet.sock         event socket
  ~/.onet/events.ndjson         event history
  ~/.onet/state.json            sessions One Tree started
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
			fmt.Println("onet", version)
			return
		case "help", "--help", "-h":
			fmt.Print(usage)
			return
		}
	}
	fs := flag.NewFlagSet("onet", flag.ExitOnError)
	dir := fs.String("C", "", "repository directory")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(os.Args[1:])
	run(*dir)
}

func run(dir string) {
	// One Tree was called deckhand: move an existing install over (once).
	start, _ := filepath.Abs(firstNonEmptyStr(dir, "."))
	if r, err := git.Discover(start); err == nil {
		start = r.Root
	} else {
		start = ""
	}
	for _, n := range migrate(start) {
		fmt.Fprintln(os.Stderr, "onet: "+n)
	}
	// The global settings only: each repository adds its own .onet.toml.
	cfg, err := config.Load("")
	if err != nil {
		fail(fmt.Errorf("config: %w", err))
	}
	// Started inside a repository (or pointed at one with -C), One Tree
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

// manageRepos runs onet add | remove | repos.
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
			fail(errors.New("usage: onet remove <dir>..."))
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
			fmt.Println("no repositories onboarded · onet add <dir>, or run onet inside one")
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
		fmt.Println("One Tree hooks installed in", p)
		fmt.Println("Every Claude Code session now reports to One Tree while it runs; with One Tree closed the hooks do nothing.")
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
	fmt.Println("One Tree hooks installed in", filepath.Join(abs, ".claude", "settings.local.json"))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "onet:", err)
	os.Exit(1)
}

func firstNonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
