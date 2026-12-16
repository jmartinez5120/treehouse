package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/term"
)

// showTerminal brings the terminal tab a worktree's agent runs in to the
// front: the tmux pane when Treehouse opened it, else the tab of the user's
// own terminal (found by the agent's folder and tty). With more than one
// agent in the worktree, each press moves on to the next.
func (m *Model) showTerminal(w *WT) tea.Cmd {
	if w == nil {
		return nil
	}
	if _, ok := m.paneFor(w.Path); ok {
		return m.attach(w.Path, w.Branch)
	}
	path, branch := w.Path, firstNonEmpty(w.Branch, "(detached)")
	var wts []string
	for _, x := range m.allWTs() {
		wts = append(wts, x.Path)
	}
	if m.termTurn == nil {
		m.termTurn = map[string]int{}
	}
	turn := m.termTurn[path]
	m.termTurn[path] = turn + 1
	return func() tea.Msg {
		agents := agentsIn(term.Agents(), path, wts)
		if len(agents) == 0 {
			return doneMsg{err: fmt.Errorf("no agent runs in a terminal for %s", branch)}
		}
		i := turn % len(agents)
		a := agents[i]
		where, err := term.BringForward(a)
		if err != nil {
			return doneMsg{err: err}
		}
		text := "→ " + branch + " · " + a.Name + " in " + where
		if len(agents) > 1 {
			text += fmt.Sprintf(" · %d of %d, F again for the next", i+1, len(agents))
		}
		return doneMsg{text: text}
	}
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
