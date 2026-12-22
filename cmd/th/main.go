// Treehouse: one place to create git worktrees, run AI coding agents in them,
// and watch git, GitHub PRs, conflicts and CI for all of them at once.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/hook"
	"github.com/jmartinez5120/treehouse/internal/server"
	"github.com/jmartinez5120/treehouse/internal/ui"
	"github.com/jmartinez5120/treehouse/internal/update"
)

var version = "0.1.7"

const usage = `Treehouse — manage AI coding agents across git worktrees

usage:
  th [-C dir]                 open the TUI on every onboarded repository; started
                              inside a repository (or -C dir), it onboards that one too
  th add <dir>...             onboard repositories (any folder inside one)
  th remove <dir>...          stop watching repositories (nothing on disk is touched)
  th repos                    list onboarded repositories
  th hook                     Claude Code hook entry point (reads the hook JSON on stdin)
  th codex-notify <json>      Codex notify entry point
  th install-hooks [--global | <worktree>]
                              write Treehouse's Claude Code hooks into a worktree's
                              .claude/settings.local.json (default: .) or ~/.claude/settings.json
  th emit                     forward NDJSON events from stdin to the running TUI
  th update                   install the newest release in place of this th
                              (checks its SHA-256 against the release's checksums.txt)
  th version

files:
  ~/.config/th/config.toml    settings (per-repo overrides: <repo>/.th.toml)
  ~/.th/th.sock               event socket
  ~/.th/events.ndjson         event history
  ~/.th/state.json            sessions Treehouse started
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
		case "update", "upgrade":
			if msg, ok := updateArgs(os.Args[2:]); !ok {
				fmt.Fprint(os.Stderr, msg)
				os.Exit(2)
			} else if msg != "" {
				fmt.Print(msg)
				return
			}
			selfUpdate()
			return
		case "version", "--version", "-v":
			fmt.Println("th", version)
			return
		case "help", "--help", "-h":
			fmt.Print(usage)
			return
		}
	}
	fs := flag.NewFlagSet("th", flag.ExitOnError)
	dir := fs.String("C", "", "repository directory")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = fs.Parse(os.Args[1:])
	run(*dir)
}

func run(dir string) {
	// Treehouse was called One Tree (onet) and deckhand: move an existing
	// install over (once).
	start, _ := filepath.Abs(firstNonEmptyStr(dir, "."))
	if r, err := git.Discover(start); err == nil {
		start = r.Root
	} else {
		start = ""
	}
	for _, n := range migrate(start) {
		fmt.Fprintln(os.Stderr, "th: "+n)
	}
	// The global settings only: each repository adds its own .th.toml.
	cfg, err := config.Load("")
	if err != nil {
		fail(fmt.Errorf("config: %w", err))
	}
	// Started inside a repository (or pointed at one with -C), Treehouse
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
	m := ui.New(ui.Options{Repo: repo, Config: cfg, Server: srv, Version: version})
	// Mouse: clicks and the wheel. Hold Option (iTerm2) or fn (Terminal.app)
	// while dragging to select text natively.
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err = p.Run()
	m.Shutdown()
	if err != nil {
		fail(err)
	}
}

// manageRepos runs th add | remove | repos.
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
			fail(errors.New("usage: th remove <dir>..."))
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
			fmt.Println("no repositories onboarded · th add <dir>, or run th inside one")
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
		fmt.Println("Treehouse hooks installed in", p)
		fmt.Println("Every Claude Code session now reports to Treehouse while it runs; with Treehouse closed the hooks do nothing.")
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
	fmt.Println("Treehouse hooks installed in", filepath.Join(abs, ".claude", "settings.local.json"))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "th:", err)
	os.Exit(1)
}

func firstNonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

const updateUsage = `usage: th update

Installs the newest Treehouse release in place of this th: it downloads the
archive for this system from GitHub, checks it against checksums.txt and
swaps the binary. A th installed with go install is updated with go install.
Restart th afterwards.
`

// updateArgs checks th update's arguments: help prints the usage (and does
// not update); anything else is an error, so a typo never updates by surprise.
func updateArgs(args []string) (string, bool) {
	if len(args) == 0 {
		return "", true
	}
	switch args[0] {
	case "-h", "--help", "help":
		return updateUsage, true
	}
	return "th update: unknown argument " + args[0] + "\n\n" + updateUsage, false
}

// selfUpdate installs the newest release over this binary (th update).
func selfUpdate() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	r, err := update.Latest(ctx)
	if err != nil {
		fail(err)
	}
	if update.Valid(version) && !update.Newer(version, r.Version()) {
		fmt.Println("th", version, "is the latest")
		return
	}
	exe, err := update.Executable()
	if err != nil {
		fail(err)
	}
	fmt.Printf("th %s → %s: installing %s…\n", version, r.Tag, exe)
	if err := update.Install(ctx, r, exe); err != nil {
		fail(err)
	}
	fmt.Printf("✓ installed %s · restart th to use it\n", r.Tag)
}
