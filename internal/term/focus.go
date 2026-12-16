package term

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// An Agent is an AI CLI running in some terminal tab: Treehouse finds it by
// its working folder, then brings that tab to the front.
type Agent struct {
	Pid  int
	TTY  string // ttys004 (no /dev/)
	Cwd  string
	Name string // claude, codex…
}

// agentNames are the process names of the AI CLIs Treehouse knows.
var agentNames = map[string]bool{
	"claude": true, "codex": true, "gemini": true, "aider": true,
	"opencode": true, "cursor-agent": true, "amp": true, "goose": true,
}

type proc struct {
	pid, ppid int
	tty, comm string
}

// procs lists every process with its parent, terminal and command.
func procs() map[int]proc {
	out, err := exec.Command("ps", "-axww", "-o", "pid=,ppid=,tty=,comm=").Output()
	if err != nil {
		return nil
	}
	ps := map[int]proc{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		// comm is the rest of the line: app paths hold spaces.
		comm := strings.TrimSpace(line[strings.Index(line, f[2])+len(f[2]):])
		ps[pid] = proc{pid: pid, ppid: ppid, tty: f[2], comm: comm}
	}
	return ps
}

func hasTTY(t string) bool { return t != "" && t != "??" && t != "?" && t != "-" }

// isAgent tells an AI CLI process from the rest. Some are installed as node
// scripts; those show as "node" and are told apart by their arguments.
func isAgent(p proc) (string, bool) {
	base := strings.TrimPrefix(filepath.Base(p.comm), "-")
	if agentNames[base] {
		return base, true
	}
	if base == "node" || base == "bun" {
		out, err := exec.Command("ps", "-ww", "-o", "args=", "-p", strconv.Itoa(p.pid)).Output()
		if err != nil {
			return "", false
		}
		for _, a := range strings.Fields(string(out))[1:] {
			if n := filepath.Base(a); agentNames[n] {
				return n, true
			}
			if strings.Contains(a, "claude-code") {
				return "claude", true
			}
		}
	}
	return "", false
}

// cwds returns the working folder of each process.
func cwds(pids []int) map[int]string {
	res := map[int]string{}
	if len(pids) == 0 {
		return res
	}
	if runtime.GOOS == "linux" {
		for _, p := range pids {
			if d, err := os.Readlink("/proc/" + strconv.Itoa(p) + "/cwd"); err == nil {
				res[p] = d
			}
		}
		return res
	}
	ids := make([]string, len(pids))
	for i, p := range pids {
		ids[i] = strconv.Itoa(p)
	}
	out, _ := exec.Command("lsof", "-a", "-d", "cwd", "-Fn", "-p", strings.Join(ids, ",")).Output()
	cur := 0
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			cur, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && cur > 0:
			res[cur] = line[1:]
		}
	}
	return res
}

// Agents lists the AI CLIs running in a terminal, oldest first.
func Agents() []Agent {
	ps := procs()
	var found []Agent
	var pids []int
	for _, p := range ps {
		if !hasTTY(p.tty) {
			continue
		}
		if name, ok := isAgent(p); ok {
			// A CLI that runs a copy of itself (a wrapper and the real
			// binary) counts once: keep the outermost on the same tty.
			if parent, ok := ps[p.ppid]; ok && parent.tty == p.tty {
				if _, alsoAgent := isAgent(parent); alsoAgent {
					continue
				}
			}
			found = append(found, Agent{Pid: p.pid, TTY: strings.TrimPrefix(p.tty, "/dev/"), Name: name})
			pids = append(pids, p.pid)
		}
	}
	dirs := cwds(pids)
	for i := range found {
		d := dirs[found[i].Pid]
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		found[i].Cwd = d
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Pid < found[j].Pid })
	return found
}

// Host is the app (or tmux) that draws an agent's terminal.
type Host struct {
	Kind string // terminal, iterm, wezterm, kitty, ghostty, alacritty, tmux, app, ""
	Name string // for people: Terminal, iTerm2, Ghostty, Visual Studio Code…
	App  string // the .app bundle, to bring it forward
}

// HostOf walks up from pid's parent to the terminal that shows it.
func HostOf(pid int) Host {
	ps := procs()
	for i, p := 0, ps[ps[pid].ppid]; i < 64 && p.pid > 1; i, p = i+1, ps[p.ppid] {
		base := strings.ToLower(filepath.Base(p.comm))
		if strings.HasPrefix(base, "tmux") {
			return Host{Kind: "tmux", Name: "tmux"}
		}
		if j := strings.Index(p.comm, ".app/"); j >= 0 {
			app := p.comm[:j+4]
			name := strings.TrimSuffix(filepath.Base(app), ".app")
			h := Host{Kind: "app", Name: name, App: app}
			switch strings.ToLower(name) {
			case "terminal":
				h.Kind = "terminal"
			case "iterm", "iterm2":
				h.Kind, h.Name = "iterm", "iTerm2"
			case "wezterm":
				h.Kind = "wezterm"
			case "kitty":
				h.Kind = "kitty"
			case "ghostty":
				h.Kind = "ghostty"
			case "alacritty":
				h.Kind = "alacritty"
			}
			return h
		}
		switch base {
		case "wezterm-gui", "wezterm-mux-server":
			return Host{Kind: "wezterm", Name: "WezTerm"}
		case "kitty":
			return Host{Kind: "kitty", Name: "kitty"}
		case "ghostty":
			return Host{Kind: "ghostty", Name: "Ghostty"}
		case "alacritty":
			return Host{Kind: "alacritty", Name: "Alacritty"}
		}
	}
	return Host{}
}

// BringForward shows the terminal tab an agent runs in: it selects the tab
// and raises its window. It says where the agent is.
func BringForward(a Agent) (string, error) {
	return bring(a, 0)
}

func bring(a Agent, depth int) (string, error) {
	h := HostOf(a.Pid)
	tty := "/dev/" + a.TTY
	switch h.Kind {
	case "tmux":
		where, client, err := bringTmux(tty)
		if err != nil || depth > 0 {
			return where, err
		}
		if client.Pid == 0 {
			return where + " (no terminal has it open · tmux attach -t " + client.Name + ")", nil
		}
		// tmux draws in a terminal tab of its own: show that one too.
		outer, err := bring(client, depth+1)
		if err != nil {
			return where, nil
		}
		return outer + " · " + where, nil
	case "terminal":
		out, err := osascriptOut(
			`tell application "Terminal"`,
			`repeat with w in windows`,
			`set i to 0`,
			`repeat with t in tabs of w`,
			`set i to i + 1`,
			`if tty of t is "`+asQuote(tty)+`" then`,
			`set miniaturized of w to false`,
			`set selected of t to true`,
			`set index of w to 1`,
			`activate`,
			`return (i as text) & "/" & ((count of tabs of w) as text)`,
			`end if`,
			`end repeat`,
			`end repeat`,
			`end tell`,
			`return ""`)
		if err != nil {
			return "", err
		}
		if out == "" {
			return "", fmt.Errorf("no Terminal tab is on %s", a.TTY)
		}
		return "Terminal" + tabNote(out), nil
	case "iterm":
		out, err := osascriptOut(
			`tell application id "com.googlecode.iterm2"`,
			`repeat with w in windows`,
			`set i to 0`,
			`repeat with t in tabs of w`,
			`set i to i + 1`,
			`repeat with s in sessions of t`,
			`if tty of s is "`+asQuote(tty)+`" then`,
			`select w`,
			`tell t to select`,
			`tell s to select`,
			`activate`,
			`return (i as text) & "/" & ((count of tabs of w) as text)`,
			`end if`,
			`end repeat`,
			`end repeat`,
			`end repeat`,
			`end tell`,
			`return ""`)
		if err != nil {
			return "", err
		}
		if out == "" {
			return "", fmt.Errorf("no iTerm2 session is on %s", a.TTY)
		}
		return "iTerm2" + tabNote(out), nil
	case "wezterm":
		if err := bringWezTerm(tty); err != nil {
			return "", err
		}
		raise(h)
		return "WezTerm", nil
	case "kitty":
		if err := bringKitty(a.Pid); err != nil {
			raise(h)
			return "", fmt.Errorf("kitty can't be told which tab (turn on allow_remote_control) · it's on %s", a.TTY)
		}
		raise(h)
		return "kitty", nil
	case "":
		return "", fmt.Errorf("can't tell which terminal it runs in · it's on %s", a.TTY)
	}
	// Ghostty, Alacritty, an editor's terminal: raise the app, and say which
	// tab to look for.
	if err := raise(h); err != nil {
		return "", err
	}
	return h.Name + " (it can't be told which tab · look for " + a.TTY + ")", nil
}

func tabNote(out string) string {
	i, n, _ := strings.Cut(out, "/")
	if n == "1" || n == "" {
		return ""
	}
	return " · tab " + i + " of " + n
}

// raise brings a terminal app to the front.
func raise(h Host) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	target := h.App
	if target == "" {
		target = h.Name
	}
	if target == "" {
		return fmt.Errorf("no app to bring forward")
	}
	if err := exec.Command("open", "-a", target).Run(); err != nil {
		return fmt.Errorf("can't bring %s forward: %w", h.Name, err)
	}
	return nil
}

// bringTmux selects the tmux pane on tty, in whichever session holds it, and
// returns the tmux client that shows that session (its terminal is the one
// to raise). With no client on the session, one on another session is
// switched to it; with none at all, the client has no Pid and Name is the
// session to attach.
func bringTmux(tty string) (string, Agent, error) {
	out, err := tmux("list-panes", "-a", "-F", "#{pane_tty}\t#{pane_id}\t#{session_name}\t#{window_index}")
	if err != nil {
		return "", Agent{}, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 4 || f[0] != tty {
			continue
		}
		sess := f[2]
		if _, err := tmux("select-window", "-t", f[1]); err != nil {
			return "", Agent{}, err
		}
		if _, err := tmux("select-pane", "-t", f[1]); err != nil {
			return "", Agent{}, err
		}
		where := "tmux " + sess + ":" + f[3]
		client := Agent{Name: sess}
		cl, _ := tmux("list-clients", "-F", "#{client_pid}\t#{client_tty}\t#{client_session}")
		var other Agent
		for _, c := range strings.Split(cl, "\n") {
			g := strings.Split(c, "\t")
			if len(g) != 3 {
				continue
			}
			pid, _ := strconv.Atoi(g[0])
			a := Agent{Pid: pid, TTY: strings.TrimPrefix(g[1], "/dev/"), Name: "tmux"}
			if g[2] == sess {
				return where, a, nil
			}
			if other.Pid == 0 {
				other = a
			}
		}
		if other.Pid != 0 {
			if _, err := tmux("switch-client", "-c", "/dev/"+other.TTY, "-t", sess); err == nil {
				return where, other, nil
			}
		}
		return where, client, nil
	}
	return "", Agent{}, fmt.Errorf("no tmux pane is on %s", tty)
}

func bringWezTerm(tty string) error {
	out, err := exec.Command("wezterm", "cli", "list", "--format", "json").Output()
	if err != nil {
		return fmt.Errorf("wezterm cli: %w", err)
	}
	var panes []struct {
		PaneID  int    `json:"pane_id"`
		TTYName string `json:"tty_name"`
	}
	if err := json.Unmarshal(out, &panes); err != nil {
		return err
	}
	for _, p := range panes {
		if p.TTYName == tty {
			return exec.Command("wezterm", "cli", "activate-pane", "--pane-id", strconv.Itoa(p.PaneID)).Run()
		}
	}
	return fmt.Errorf("no WezTerm pane is on %s", tty)
}

// bringKitty focuses the kitty window whose shell is pid or one of its
// parents (kitty knows a window by the process it started).
func bringKitty(pid int) error {
	if _, err := exec.LookPath("kitty"); err != nil {
		return err
	}
	ps := procs()
	for i, p := 0, ps[pid]; i < 16 && p.pid > 1; i, p = i+1, ps[p.ppid] {
		if exec.Command("kitty", "@", "focus-window", "--match", "pid:"+strconv.Itoa(p.pid)).Run() == nil {
			return nil
		}
	}
	return fmt.Errorf("no kitty window holds pid %d", pid)
}

func osascriptOut(lines ...string) (string, error) {
	var args []string
	for _, l := range lines {
		args = append(args, "-e", l)
	}
	out, err := exec.Command("osascript", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("osascript: %s", strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
