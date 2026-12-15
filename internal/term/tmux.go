// Package term starts and drives agent sessions in tmux.
package term

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// SessionName is the tmux session One Tree uses when it is not itself inside tmux.
const SessionName = "onet"

// Pane is a tmux pane.
type Pane struct {
	ID         string // %12
	Window     string // @4
	Session    string
	Pid        int
	Dead       bool
	ExitStatus int
	Command    string
	Path       string
}

// Available reports whether tmux is installed.
func Available() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

// Inside reports whether One Tree runs inside tmux.
func Inside() bool { return os.Getenv("TMUX") != "" }

func tmux(args ...string) (string, error) {
	cmd := exec.Command("tmux", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("tmux %s: %s", args[0], msg)
	}
	return strings.TrimSpace(out.String()), nil
}

const paneFmt = "#{pane_id}\t#{window_id}\t#{session_name}\t#{pane_pid}\t#{pane_dead}\t#{pane_dead_status}\t#{pane_current_command}\t#{pane_current_path}"

func parsePane(line string) (Pane, bool) {
	f := strings.Split(line, "\t")
	if len(f) < 8 {
		return Pane{}, false
	}
	pid, _ := strconv.Atoi(f[3])
	st, _ := strconv.Atoi(f[5])
	return Pane{ID: f[0], Window: f[1], Session: f[2], Pid: pid, Dead: f[4] == "1", ExitStatus: st, Command: f[6], Path: f[7]}, true
}

// Launch starts command in dir. mode is "tmux-window" or "tmux-split".
// env is passed with -e. The pane stays open after exit so the exit status
// can be read (remain-on-exit).
func Launch(mode, dir, name, command string, env map[string]string) (Pane, error) {
	var args []string
	inside := Inside()
	switch {
	case mode == "tmux-split" && inside:
		args = []string{"split-window", "-h", "-d", "-P", "-F", paneFmt, "-c", dir}
	case inside:
		args = []string{"new-window", "-d", "-P", "-F", paneFmt, "-n", name, "-c", dir}
	default:
		if _, err := tmux("has-session", "-t", "="+SessionName); err != nil {
			args = []string{"new-session", "-d", "-P", "-F", paneFmt, "-s", SessionName, "-n", name, "-c", dir}
		} else {
			args = []string{"new-window", "-d", "-P", "-F", paneFmt, "-t", SessionName + ":", "-n", name, "-c", dir}
		}
	}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	args = append(args, command)
	out, err := tmux(args...)
	if err != nil {
		return Pane{}, err
	}
	p, ok := parsePane(strings.Split(out, "\n")[0])
	if !ok {
		return Pane{}, fmt.Errorf("tmux: unexpected output %q", out)
	}
	_, _ = tmux("set-option", "-p", "-t", p.ID, "remain-on-exit", "on")
	return p, nil
}

// LaunchStyled is Launch, then the pane gets the worktree's theme.
func LaunchStyled(mode, dir, name, command string, env map[string]string, st *Style) (Pane, error) {
	p, err := Launch(mode, dir, name, command, env)
	if err == nil {
		StylePane(p.ID, st)
	}
	return p, err
}

// Panes lists all panes on the server, keyed by pane id.
func Panes() map[string]Pane {
	out, err := tmux("list-panes", "-a", "-F", paneFmt)
	res := map[string]Pane{}
	if err != nil {
		return res
	}
	for _, l := range strings.Split(out, "\n") {
		if p, ok := parsePane(l); ok {
			res[p.ID] = p
		}
	}
	return res
}

// SendText pastes text into the pane (bracketed paste, so multi-line prompts
// arrive as one message) and presses Enter.
func SendText(pane, text string, enter bool) error {
	cmd := exec.Command("tmux", "load-buffer", "-b", "onet", "-")
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux load-buffer: %s", strings.TrimSpace(string(out)))
	}
	if _, err := tmux("paste-buffer", "-p", "-d", "-b", "onet", "-t", pane); err != nil {
		return err
	}
	if enter {
		_, err := tmux("send-keys", "-t", pane, "Enter")
		return err
	}
	return nil
}

// Interrupt sends Ctrl-C.
func Interrupt(pane string) error {
	_, err := tmux("send-keys", "-t", pane, "C-c")
	return err
}

// Escape sends Esc (stops a Claude Code turn without quitting).
func Escape(pane string) error {
	_, err := tmux("send-keys", "-t", pane, "Escape")
	return err
}

// Kill closes the pane.
func Kill(pane string) error {
	_, err := tmux("kill-pane", "-t", pane)
	return err
}

// Respawn restarts the pane with a new command.
func Respawn(pane, dir, command string) error {
	_, err := tmux("respawn-pane", "-k", "-t", pane, "-c", dir, command)
	return err
}

// Focus switches the current tmux client to the pane (One Tree inside tmux).
func Focus(p Pane) error {
	if _, err := tmux("select-window", "-t", p.Window); err != nil {
		return err
	}
	_, _ = tmux("select-pane", "-t", p.ID)
	if p.Session != "" {
		_, _ = tmux("switch-client", "-t", p.Session)
	}
	return nil
}

// AttachCmd returns a command that hands the whole terminal to the pane's
// tmux session (One Tree outside tmux). Detach (prefix d) returns to One Tree.
func AttachCmd(p Pane) *exec.Cmd {
	return exec.Command("tmux", "attach-session", "-t", p.Session, ";", "select-window", "-t", p.Window, ";", "select-pane", "-t", p.ID)
}

// Capture returns the last n lines shown in the pane.
func Capture(pane string, n int) string {
	out, _ := tmux("capture-pane", "-p", "-J", "-t", pane, "-S", "-"+strconv.Itoa(n))
	return out
}

// ShellQuote quotes s for sh.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t\n'\"$`\\!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
