package term

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Terminals One Tree can open a new window in. "auto" picks the one One Tree
// itself runs in; anything containing {cmd} is a custom command template
// (with {dir} for the folder), run through sh.
var Terminals = []string{"auto", "terminal", "iterm", "ghostty", "wezterm", "kitty", "alacritty", "tmux"}

// TerminalLabel names a terminal setting for people.
func TerminalLabel(t string) string {
	switch Resolve(t) {
	case "terminal":
		return "Terminal.app"
	case "iterm":
		return "iTerm2"
	case "ghostty":
		return "Ghostty"
	case "wezterm":
		return "WezTerm"
	case "kitty":
		return "kitty"
	case "alacritty":
		return "Alacritty"
	case "tmux":
		return "a tmux window"
	case "linux":
		return "a terminal window"
	case "":
		return "no terminal found"
	}
	return "custom command"
}

// Resolve turns "auto" (or "") into the terminal One Tree runs in.
func Resolve(t string) string {
	t = strings.TrimSpace(t)
	if t != "" && t != "auto" {
		return t
	}
	switch os.Getenv("TERM_PROGRAM") {
	case "Apple_Terminal":
		return "terminal"
	case "iTerm.app":
		return "iterm"
	case "ghostty":
		return "ghostty"
	case "WezTerm":
		return "wezterm"
	case "tmux":
		return "tmux"
	}
	switch {
	case os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("TERM") == "xterm-kitty":
		return "kitty"
	case os.Getenv("ALACRITTY_WINDOW_ID") != "":
		return "alacritty"
	case os.Getenv("GHOSTTY_RESOURCES_DIR") != "":
		return "ghostty"
	case Inside():
		return "tmux"
	case runtime.GOOS == "darwin":
		return "terminal"
	case runtime.GOOS == "linux":
		return "linux"
	}
	return ""
}

// OpenWindow opens a new terminal window in dir running command (empty: just
// a shell). The window keeps a shell open after the command exits, so its
// output stays readable.
func OpenWindow(terminal, dir, title, command string) error {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	// What the new window runs: the command, then an interactive shell.
	script := "cd " + ShellQuote(dir)
	if command != "" {
		script += " && " + command
	}
	full := script + "; exec " + ShellQuote(shell) + " -l"
	argv := []string{shell, "-lc", full}

	t := Resolve(terminal)
	switch {
	case strings.Contains(t, "{cmd}"):
		c := strings.ReplaceAll(t, "{dir}", ShellQuote(dir))
		c = strings.ReplaceAll(c, "{cmd}", ShellQuote(full))
		return start("sh", "-c", c)
	case t == "terminal":
		// Terminal runs the script in the user's own shell.
		return osascript(`tell application "Terminal"`, `do script "`+asQuote(script)+`"`, `activate`, `end tell`)
	case t == "iterm":
		return osascript(`tell application "iTerm"`, `create window with default profile`,
			`tell current session of current window to write text "`+asQuote(script)+`"`, `activate`, `end tell`)
	case t == "ghostty":
		if runtime.GOOS == "darwin" {
			return start(append([]string{"open", "-na", "Ghostty", "--args", "--working-directory=" + dir, "-e"}, argv...)...)
		}
		return start(append([]string{"ghostty", "--working-directory=" + dir, "-e"}, argv...)...)
	case t == "wezterm":
		if _, err := exec.LookPath("wezterm"); err != nil && runtime.GOOS == "darwin" {
			return start(append([]string{"open", "-na", "WezTerm", "--args", "start", "--cwd", dir, "--"}, argv...)...)
		}
		return start(append([]string{"wezterm", "start", "--cwd", dir, "--"}, argv...)...)
	case t == "kitty":
		if _, err := exec.LookPath("kitty"); err != nil && runtime.GOOS == "darwin" {
			return start(append([]string{"open", "-na", "kitty", "--args", "--directory", dir}, argv...)...)
		}
		return start(append([]string{"kitty", "--directory", dir}, argv...)...)
	case t == "alacritty":
		if _, err := exec.LookPath("alacritty"); err != nil && runtime.GOOS == "darwin" {
			return start(append([]string{"open", "-na", "Alacritty", "--args", "--working-directory", dir, "-e"}, argv...)...)
		}
		return start(append([]string{"alacritty", "--working-directory", dir, "-e"}, argv...)...)
	case t == "tmux":
		target := []string{}
		if !Inside() {
			if _, err := tmux("has-session", "-t", "="+SessionName); err != nil {
				_, err := tmux("new-session", "-d", "-s", SessionName, "-n", title, "-c", dir, full)
				return err
			}
			target = []string{"-t", "=" + SessionName + ":"}
		}
		_, err := tmux(append(append([]string{"new-window"}, target...), "-n", title, "-c", dir, full)...)
		return err
	case t == "linux":
		for _, c := range [][]string{
			append([]string{"x-terminal-emulator", "-e"}, argv...),
			append([]string{"gnome-terminal", "--working-directory=" + dir, "--"}, argv...),
			append([]string{"konsole", "--workdir", dir, "-e"}, argv...),
			append([]string{"xterm", "-e"}, argv...),
		} {
			if _, err := exec.LookPath(c[0]); err == nil {
				return start(c...)
			}
		}
		return fmt.Errorf("no terminal emulator found · set one in Settings (,) → new terminal")
	}
	return fmt.Errorf("can't open a terminal window here · set one in Settings (,) → new terminal")
}

// start runs a launcher detached: the window outlives One Tree.
func start(argv ...string) error {
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	if err := c.Start(); err != nil {
		return fmt.Errorf("%s: %w", argv[0], err)
	}
	go func() { _ = c.Wait() }()
	return nil
}

func osascript(lines ...string) error {
	var args []string
	for _, l := range lines {
		args = append(args, "-e", l)
	}
	out, err := exec.Command("osascript", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("osascript: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// asQuote escapes s for an AppleScript string literal.
func asQuote(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
