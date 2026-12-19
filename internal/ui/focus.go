package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/term"
)

// termTurn counts F presses on one worktree, so pressing again moves on to
// its next agent; a press after a pause starts from the best one again.
type termTurn struct {
	n  int
	at time.Time
}

const termTurnReset = 8 * time.Second

// showTerminal brings the terminal tab a worktree's agent runs in to the
// front, found by the agent's folder and tty: a tab of the user's terminal,
// or a tmux pane (Treehouse's own included) in the tab tmux shows in. It
// never takes over Treehouse's own window (that is attach, a in the menu).
// With more than one agent in the worktree, the first press goes to the best
// one (rankAgents) and each press after that moves on to the next.
func (m *Model) showTerminal(w *WT) tea.Cmd {
	if w == nil {
		return nil
	}
	path, branch := w.Path, firstNonEmpty(w.Branch, "(detached)")
	var wts []string
	for _, x := range m.allWTs() {
		wts = append(wts, x.Path)
	}
	if m.termTurn == nil {
		m.termTurn = map[string]termTurn{}
	}
	t := m.termTurn[path]
	if time.Since(t.at) > termTurnReset {
		t.n = 0
	}
	turn := t.n
	m.termTurn[path] = termTurn{n: turn + 1, at: time.Now()}
	sessID := ""
	if s := m.sessionFor(path); s != nil {
		sessID = s.ID
	}
	return func() tea.Msg {
		agents := rankAgents(agentsIn(term.Agents(), path, wts), sessID, term.Visible)
		if len(agents) == 0 {
			return noTermMsg{path: path, branch: branch}
		}
		i := turn % len(agents)
		a := agents[i]
		where, err := term.BringForward(a)
		var no *term.NotOpen
		if errors.As(err, &no) {
			return noTermMsg{path: path, branch: branch, no: no}
		}
		if err != nil {
			return doneMsg{err: err}
		}
		text := "→ " + branch + " · " + a.Name
		if a.Title != "" {
			text += " “" + a.Title + "”"
		}
		text += " in " + where
		if len(agents) > 1 {
			text += fmt.Sprintf(" · %d of %d, F again for the next", i+1, len(agents))
		}
		return doneMsg{text: text}
	}
}

// noTermMsg: F found no terminal on screen for a worktree's agent.
type noTermMsg struct {
	path, branch string
	no           *term.NotOpen // nil: no agent runs there at all
}

// onNoTerm shows the "no terminal found" pop-up. When the agent sits in a
// tmux session nobody has open, it offers to open that in a new window.
func (m *Model) onNoTerm(msg noTermMsg) {
	const title = "NO TERMINAL FOUND"
	switch {
	case msg.no == nil:
		m.ov = noticeOverlay(title,
			"No agent is running in a terminal for "+msg.branch+".",
			"",
			"⏎ on the lane starts a new one.")
	case msg.no.Tmux != "":
		sess, dir := msg.no.Tmux, msg.path
		open := m.cfg.Agents.Terminal
		o := confirmOverlay(title, "", func(m *Model) tea.Cmd {
			return func() tea.Msg {
				if err := term.OpenAttached(open, dir, sess); err != nil {
					return doneMsg{err: err}
				}
				return doneMsg{text: "→ " + msg.branch + " · opened tmux " + sess + " in a new " + term.TerminalLabel(open) + " window"}
			}
		})
		o.lines = []string{
			"The agent in " + msg.branch + " runs in tmux, window " + strings.TrimPrefix(msg.no.Where, "tmux ") + ", but no terminal has that tmux session open.",
			"",
			"To see it yourself: tmux attach -t " + sess,
			"",
			"Open it in a new " + term.TerminalLabel(open) + " window?",
		}
		m.ov = o
	default:
		m.ov = noticeOverlay(title,
			"The agent in "+msg.branch+" is on "+msg.no.Agent.TTY+", but no open terminal tab shows it.")
	}
}

// rankAgents orders a worktree's agents for F: the ones on screen somewhere
// before tmux panes nobody has open; among those, the lane's own session,
// then the one used most recently.
func rankAgents(as []term.Agent, sessID string, visible func(term.Agent) bool) []term.Agent {
	if len(as) < 2 {
		return as
	}
	vis := map[int]bool{}
	for _, a := range as {
		vis[a.Pid] = visible(a)
	}
	sort.SliceStable(as, func(i, j int) bool {
		a, b := as[i], as[j]
		if vis[a.Pid] != vis[b.Pid] {
			return vis[a.Pid]
		}
		if mine := sessID != "" && a.Session == sessID; mine != (sessID != "" && b.Session == sessID) {
			return mine
		}
		return a.Used.After(b.Used)
	})
	return as
}

// agentsIn keeps the agents working in the worktree at path: their folder is
// in it, and not in another worktree nested inside it.
func agentsIn(all []term.Agent, path string, wts []string) []term.Agent {
	real := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	in := func(dir, root string) bool {
		return dir == root || strings.HasPrefix(dir, root+string(filepath.Separator))
	}
	root := real(path)
	var deeper []string
	for _, w := range wts {
		if r := real(w); r != root && in(r, root) {
			deeper = append(deeper, r)
		}
	}
	var out []term.Agent
next:
	for _, a := range all {
		if a.Cwd == "" || !in(a.Cwd, root) {
			continue
		}
		for _, d := range deeper {
			if in(a.Cwd, d) {
				continue next
			}
		}
		out = append(out, a)
	}
	return out
}
