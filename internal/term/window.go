package term

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Terminals Treehouse can open a new window in. "auto" picks the one Treehouse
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

// Resolve turns "auto" (or "") into the terminal Treehouse runs in.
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
func OpenWindow(terminal, dir, title, command string, st *Style) error {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	// What the new window runs: the command, then an interactive shell.
	script := "cd " + ShellQuote(dir)
	if command != "" {
		script += " && " + command
	}
	t := Resolve(terminal)
	if st != nil && t != "terminal" && t != "iterm" && t != "tmux" {
		// Other terminals take the colors as escape codes (OSC 10/11/12)
		// written by the window itself before the command starts.
		script = st.osc() + "; " + script
	}
	full := script + "; exec " + ShellQuote(shell) + " -l"
	argv := []string{shell, "-lc", full}

	switch {
	case strings.Contains(t, "{cmd}"):
		c := strings.ReplaceAll(t, "{dir}", ShellQuote(dir))
		c = strings.ReplaceAll(c, "{cmd}", ShellQuote(full))
		return start("sh", "-c", c)
	case t == "terminal":
		// Terminal runs the script in the user's own shell.
		lines := []string{`tell application "Terminal"`, `set t to do script "` + asQuote(script) + `"`}
		if st != nil {
			lines = append(lines,
				`set background color of t to `+st.rgb(st.BG),
				`set normal text color of t to `+st.rgb(st.FG),
				`set bold text color of t to `+st.rgb(st.Accent),
				`set cursor color of t to `+st.rgb(st.Accent),
				`set custom title of t to "`+asQuote(st.Title)+`"`,
				`set title displays custom title of t to true`)
		}
		return osascript(append(lines, `activate`, `end tell`)...)
	case t == "iterm":
		lines := []string{`tell application "iTerm"`, `set w to (create window with default profile)`, `tell current session of w`}
		if st != nil {
			lines = append(lines,
				`set background color to `+st.rgb(st.BG),
				`set foreground color to `+st.rgb(st.FG),
				`set bold color to `+st.rgb(st.Accent),
				`set cursor color to `+st.rgb(st.Accent),
				`set selection color to `+st.rgb(st.Sel),
				`set name to "`+asQuote(st.Title)+`"`)
		}
		lines = append(lines, `write text "`+asQuote(script)+`"`, `end tell`, `activate`, `end tell`)
		return osascript(lines...)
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
				out, err := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", SessionName, "-n", title, "-c", dir, full)
				if err == nil {
					StylePane(strings.TrimSpace(out), st)
				}
				return err
			}
			target = []string{"-t", "=" + SessionName + ":"}
		}
		out, err := tmux(append(append([]string{"new-window", "-P", "-F", "#{pane_id}"}, target...), "-n", title, "-c", dir, full)...)
		if err == nil {
			StylePane(strings.TrimSpace(out), st)
		}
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

// start runs a launcher detached: the window outlives Treehouse.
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

// Style colors a terminal window or tmux pane (a worktree's terminal theme).
type Style struct {
	Title               string
	BG, FG, Accent, Sel string // #RRGGBB
	RGB16               func(hex string) string
}

func (s *Style) rgb(hex string) string {
	if s.RGB16 != nil {
		return s.RGB16(hex)
	}
	return "{0, 0, 0}"
}

// osc is the shell command that sets the colors and title through escape
// codes: OSC 11 background, 10 text, 12 cursor, 17 selection, 2 title.
func (s *Style) osc() string {
	seq := "\\033]11;" + s.BG + "\\007\\033]10;" + s.FG + "\\007\\033]12;" + s.Accent + "\\007\\033]17;" + s.Sel + "\\007\\033]2;%s\\007"
	return "printf '" + seq + "' " + ShellQuote(s.Title)
}

// StylePane gives a tmux pane the style's colors (its own pane style, so
// panes split side by side keep theirs) and borders in its accent.
func StylePane(pane string, st *Style) {
	if pane == "" || st == nil {
		return
	}
	style := "bg=" + st.BG + ",fg=" + st.FG
	for _, opt := range []string{"window-style", "window-active-style"} {
		if _, err := tmux("set-option", "-p", "-t", pane, opt, style); err != nil {
			_, _ = tmux("select-pane", "-t", pane, "-P", style) // tmux before 3.0
			break
		}
	}
	_, _ = tmux("set-option", "-p", "-t", pane, "pane-active-border-style", "fg="+st.Accent)
	_, _ = tmux("select-pane", "-t", pane, "-T", st.Title)
}
