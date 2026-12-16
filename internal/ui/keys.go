package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/git"
	"github.com/jmartinez5120/treehouse/internal/term"
	"github.com/jmartinez5120/treehouse/internal/theme"
)

const helpText = `Treehouse · keys

  1 2 3 4 ,      Bridge · Agents · PRs · CI · Settings
  n              new worktree (pick the repository in the form)
  a              add repositories: the ones in your repositories folder, added
                 with space (the first time, it asks where that folder is;
                 c changes it) · O lists the ones Treehouse watches
  ⏎              the worktree's menu: attach or start its agent, open it in a new
                 terminal (shell, Claude Code with a model, Codex, …), editor,
                 Finder, PR, rebase, delete the worktree (keep or drop the branch)
  F              bring the agent's terminal to the front: the tab it runs in
                 (Terminal, iTerm2, WezTerm, kitty, tmux) is selected and its
                 window raised; F again goes to the next agent in that worktree
  i              message the agent
  r / m          rebase onto base · merge base in (aborted cleanly on conflict)
  p              open the PR (pushes and opens one if there is none)
  h              hand the conflict / CI failure log to the agent
  R              re-run failed CI jobs (CI) · restart session (Agents) · request review (PRs)
  x              kill agent · on an errored session: discard worktree
  / s            filter (repo, branch, path) · sort (activity, name, state, repo)
  t              cycle theme
  M              select mode: the mouse goes to your terminal so you can
                 highlight and copy text (anywhere, pop-ups too); M again
                 gives it back to Treehouse for clicks
  U              a new Treehouse release (↑ in the header): what's new, the
                 command to paste in a terminal (c copies it), u updates now
  ? q            help · quit

Agents   ←↑↓→ move · s stop the current turn · l full log · z zoom
         r resume with summary · c compact & restart (errored sessions)
PRs      c checkout (worktree for the PR branch) · d diff · o $EDITOR · f all PRs
CI       w watch (5s refresh) · l full job log · o open on GitHub

States: ● WORKING  ◈ WAITING (the agent asks you something in its own
terminal: F brings that terminal forward)  ◷ SCRIPT (its turn is over but a command or
subagent it started in the background still runs; it picks up when that
finishes)  ○ IDLE  ■ ERROR. Treehouse only watches: it never
approves, denies or holds a tool call.

Agents report through Claude Code hooks Treehouse writes into each worktree's
.claude/settings.local.json. To see sessions started anywhere, run once:
    th install-hooks --global
`

func (m *Model) onKey(k tea.KeyMsg) tea.Cmd {
	if k.String() == "ctrl+c" {
		return m.quit(true)
	}
	if k.String() == "M" && !m.typing() {
		return m.toggleSelect()
	}
	if m.ov != nil {
		return m.overlayKey(k)
	}
	if m.nw != nil {
		return m.nwKey(k)
	}
	if m.msgFocus {
		switch k.Type {
		case tea.KeyEsc:
			m.msgFocus = false
			m.msgIn.Blur()
			return nil
		case tea.KeyEnter:
			text := strings.TrimSpace(m.msgIn.Value())
			m.msgFocus = false
			m.msgIn.Blur()
			m.msgIn.SetValue("")
			if text == "" {
				return nil
			}
			path, branch := m.targetPath()
			if path == "" {
				return nil
			}
			return m.sendToAgent(path, branch, text)
		}
		var c tea.Cmd
		m.msgIn, c = m.msgIn.Update(k)
		return c
	}
	if m.scr == scrSettings && m.set != nil {
		return m.settingsKey(k)
	}
	switch k.String() {
	case "q":
		return m.quit(false)
	case "1":
		m.scr, m.zoom = scrBridge, false
		return nil
	case "2":
		m.scr = scrAgents
		return nil
	case "3":
		m.scr = scrPRs
		return nil
	case "4":
		m.scr = scrCI
		return m.ensureCILogs()
	case ",":
		return m.openSettings()
	case "n":
		m.openNewWT("")
		return nil
	case "O":
		m.openRepos()
		return nil
	case "t":
		m.setTheme(theme.Next(m.th.Name))
		_ = config.Save(m.cfg)
		return nil
	case "?":
		m.ov = textOverlay("HELP", helpText, false)
		return nil
	case "U":
		m.openUpdate()
		return nil
	}
	switch m.scr {
	case scrBridge:
		return m.bridgeKey(k)
	case scrAgents:
		return m.agentsKey(k)
	case scrPRs:
		return m.prsKey(k)
	case scrCI:
		return m.ciKey(k)
	}
	return nil
}

func (m *Model) quit(bool) tea.Cmd { return tea.Quit }

// targetPath is the worktree the current screen points at.
func (m *Model) targetPath() (string, string) {
	switch m.scr {
	case scrAgents:
		if s := m.selectedAgent(); s != nil {
			if w := m.wtByPath(s.Worktree); w != nil {
				return w.Path, w.Branch
			}
		}
	case scrPRs:
		if p := m.selectedPR(); p != nil {
			if w := m.wtIn(p.Root, p.Branch); w != nil {
				return w.Path, w.Branch
			}
		}
	default:
		if w := m.selectedWT(); w != nil {
			return w.Path, w.Branch
		}
	}
	return "", ""
}

func (m *Model) bridgeKey(k tea.KeyMsg) tea.Cmd {
	ls := m.lanes()
	w := m.selectedWT()
	switch k.String() {
	case "up", "k":
		m.sel = clamp(m.sel-1, 0, max(0, len(ls)-1))
	case "down", "j":
		m.sel = clamp(m.sel+1, 0, max(0, len(ls)-1))
	case "a":
		m.openAdd()
	case "home", "g":
		m.sel = 0
	case "end", "G":
		m.sel = max(0, len(ls)-1)
	case "enter":
		// The worktree's menu: attach, new terminal with any AI CLI, delete…
		m.openMenu(w)
		return nil
	case "i":
		if w != nil {
			m.msgFocus = true
			return m.msgIn.Focus()
		}
	case "r":
		if w != nil && !w.IsMain {
			return m.rebase(w.Path, w.Branch)
		}
	case "m":
		if w != nil && !w.IsMain {
			return m.mergeBase(w.Path, w.Branch)
		}
	case "p":
		if w == nil || w.IsMain {
			return nil
		}
		if p := m.prFor(w); p != nil {
			return openURL(p.URL)
		}
		wt := *w
		m.ov = confirmOverlay("OPEN PR", fmt.Sprintf("Push %s to %s and open a %s PR against %s in %s?", w.Branch, w.R.repo.Remote, map[bool]string{true: "draft", false: "ready"}[m.cfg.GitHub.NewPR != "ready"], w.R.git.Base, w.R.label()), func(m *Model) tea.Cmd {
			return m.pushAndOpenPR(&wt)
		})
	case "h":
		if w != nil {
			return m.handConflict(w)
		}
	case "x":
		if w == nil {
			return nil
		}
		path, branch := w.Path, w.Branch
		m.ov = confirmOverlay("KILL AGENT", "Stop the agent in "+branch+"? Its tmux pane is closed.", func(m *Model) tea.Cmd { return m.killAgent(path, branch) })
	case "/":
		m.ov = m.promptOverlay("FILTER WORKTREES", m.filter, "matches repository names, branch names and paths · empty clears", func(m *Model, v string) tea.Cmd {
			m.filter = strings.TrimSpace(v)
			m.sel = 0
			return nil
		})
	case "s":
		switch m.sortBy {
		case "activity":
			m.sortBy = "name"
		case "name":
			m.sortBy = "state"
		case "state":
			m.sortBy = "repo"
		default:
			m.sortBy = "activity"
		}
	case "l":
		if w != nil {
			if s := m.sessionFor(w.Path); s != nil {
				m.ov = textOverlay("LOG ─ "+w.Branch, sessionLogText(s), false)
				m.ov.scroll = max(0, len(m.ov.lines)-(m.h-8))
			}
		}
	case "o":
		if w != nil {
			return m.openEditor(w)
		}
	case "F":
		return m.showTerminal(w)
	}
	return nil
}

func (m *Model) agentsKey(k tea.KeyMsg) tea.Cmd {
	ss := m.agentSessions()
	cols := m.agentCols()
	sess := m.selectedAgent()
	var w *WT
	if sess != nil {
		w = m.wtByPath(sess.Worktree)
	}
	switch k.String() {
	case "left", "h":
		m.agSel = clamp(m.agSel-1, 0, max(0, len(ss)-1))
	case "right", "l":
		if k.String() == "l" && sess != nil {
			m.ov = textOverlay("LOG ─ "+branchOf(w), sessionLogText(sess), false)
			m.ov.scroll = max(0, len(m.ov.lines)-(m.h-8))
			return nil
		}
		m.agSel = clamp(m.agSel+1, 0, max(0, len(ss)-1))
	case "up", "k":
		m.agSel = clamp(m.agSel-cols, 0, max(0, len(ss)-1))
	case "down", "j":
		m.agSel = clamp(m.agSel+cols, 0, max(0, len(ss)-1))
	case "z":
		m.zoom = !m.zoom
	case "F":
		return m.showTerminal(w)
	case "enter":
		// The worktree's menu: attach, new terminal with any AI CLI, delete…
		m.openMenu(w)
		return nil
	case "i":
		if w != nil {
			m.msgFocus = true
			return m.msgIn.Focus()
		}
	case "s":
		if w != nil {
			if p, ok := m.paneFor(w.Path); ok {
				return func() tea.Msg {
					if err := term.Escape(p.ID); err != nil {
						return doneMsg{err: err}
					}
					return doneMsg{text: "sent Esc to the agent in " + w.Branch + " (stops the current turn)"}
				}
			}
			m.setFlash("no tmux pane for this session", true)
		}
	case "R":
		if w != nil {
			path, branch := w.Path, w.Branch
			m.ov = confirmOverlay("RESTART", "Restart the agent in "+branch+", continuing its last conversation?", func(m *Model) tea.Cmd {
				return m.restart(path, branch, true, "", "")
			})
		}
	case "r":
		if sess != nil && w != nil && sess.State == stError {
			return m.resumeWithSummary(sess, w.Branch)
		}
		if w != nil && !w.IsMain {
			return m.rebase(w.Path, w.Branch)
		}
	case "c":
		if sess != nil && w != nil && sess.State == stError {
			return m.restart(w.Path, w.Branch, true, "", "/compact")
		}
	case "x":
		if w == nil {
			return nil
		}
		path, branch := w.Path, w.Branch
		if sess != nil && sess.State == stError && !w.IsMain {
			m.ov = confirmOverlay("DISCARD WORKTREE", fmt.Sprintf("Remove %s and delete branch %s? Uncommitted work there is lost.", config.Tilde(path), branch), func(m *Model) tea.Cmd {
				return m.removeWorktree(path, branch)
			})
			return nil
		}
		m.ov = confirmOverlay("KILL AGENT", "Stop the agent in "+branch+"? Its tmux pane is closed.", func(m *Model) tea.Cmd { return m.killAgent(path, branch) })
	}
	return nil
}

func branchOf(w *WT) string {
	if w == nil {
		return "?"
	}
	return w.Branch
}

func (m *Model) prsKey(k tea.KeyMsg) tea.Cmd {
	list := m.prList()
	p := m.selectedPR()
	var w *WT
	var rs *repoState
	if p != nil {
		w = m.wtIn(p.Root, p.Branch)
		rs = m.repoByRoot(p.Root)
	}
	needWT := func() bool {
		if w == nil && p != nil {
			m.setFlash("no worktree for "+p.Branch+" · c checks it out", true)
		}
		return w != nil
	}
	switch k.String() {
	case "up", "k":
		m.prSel = clamp(m.prSel-1, 0, max(0, len(list)-1))
	case "down", "j":
		m.prSel = clamp(m.prSel+1, 0, max(0, len(list)-1))
	case "f":
		m.prShowAll = !m.prShowAll
		m.prSel = 0
	case "enter":
		if p != nil {
			return openURL(p.URL)
		}
	case "h":
		if needWT() {
			return m.handConflict(w)
		}
	case "r":
		if needWT() {
			return m.rebase(w.Path, w.Branch)
		}
	case "m":
		if needWT() {
			return m.mergeBase(w.Path, w.Branch)
		}
	case "o":
		if needWT() {
			return m.openEditor(w)
		}
	case "c":
		if p == nil {
			return nil
		}
		if w != nil {
			m.scr = scrBridge
			m.selectPath(w.Path)
			return nil
		}
		m.openNewWT(p.Branch)
	case "R":
		if p == nil || rs == nil || rs.ghc == nil {
			return nil
		}
		num, c := p.Number, rs.ghc
		m.ov = m.promptOverlay(fmt.Sprintf("REQUEST REVIEW · #%d", num), "", "a GitHub user (@name) or team (org/team)", func(m *Model, v string) tea.Cmd {
			if strings.TrimSpace(v) == "" {
				return nil
			}
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := c.RequestReview(ctx, num, v); err != nil {
					return doneMsg{err: err}
				}
				return doneMsg{text: fmt.Sprintf("review requested from %s on #%d", v, num), refresh: true}
			}
		})
	case "d":
		if p == nil || rs == nil {
			return nil
		}
		dir := rs.root()
		head := rs.repo.Remote + "/" + p.Branch
		if w != nil {
			dir, head = w.Path, "HEAD"
		}
		d, err := git.Run(dir, "diff", rs.git.BaseRef+"..."+head)
		if err != nil {
			m.setFlash(err.Error(), true)
			return nil
		}
		m.ov = textOverlay(fmt.Sprintf("DIFF ─ %s#%d %s ⇄ %s", rs.repo.Name, p.Number, p.Branch, rs.git.Base), firstNonEmpty(d, "(no changes)"), true)
	}
	return nil
}

func (m *Model) ciKey(k tea.KeyMsg) tea.Cmd {
	runs := m.ciRuns()
	r := m.selectedRun()
	switch k.String() {
	case "up", "k":
		m.ciSel = clamp(m.ciSel-1, 0, max(0, len(runs)-1))
		return m.ensureCILogs()
	case "down", "j":
		m.ciSel = clamp(m.ciSel+1, 0, max(0, len(runs)-1))
		return m.ensureCILogs()
	case "enter":
		if r != nil {
			return openURL(r.URL)
		}
	case "w":
		on := !m.watchCI.Load()
		m.watchCI.Store(on)
		if on {
			for _, r := range m.repos {
				r.sh.kickGH()
			}
			m.setFlash("watching CI · refreshing every 5s", false)
		} else {
			m.setFlash("stopped watching · polling every "+m.cfg.PollInterval().String(), false)
		}
	case "R":
		if fr := m.failureRun(); fr != nil {
			return m.rerunFailed(fr)
		}
	case "h":
		if fr := m.failureRun(); fr != nil {
			return m.handRunToAgent(fr, false)
		}
	case "l":
		target := m.failureRun()
		if r != nil && r.Status == "completed" {
			target = r
		}
		if target == nil {
			return nil
		}
		jobs := m.jobs[target.ID]
		var job = m.failedJob(target.ID)
		if job == nil && len(jobs) > 0 {
			job = &jobs[len(jobs)-1]
		}
		if job == nil {
			m.setFlash("jobs are still loading", false)
			return nil
		}
		if m.failures[job.ID] != nil {
			m.openJobLog(job.ID)
			return nil
		}
		m.ov = textOverlay("JOB LOG ─ "+job.Name, "loading…", false)
		m.ov.waitJob = job.ID
		return m.fetchJobLog(*job)
	case "o":
		if fr := m.failureRun(); fr != nil && (r == nil || r.Conclusion == "failure") {
			if j := m.failedJob(fr.ID); j != nil && j.URL != "" {
				return openURL(j.URL)
			}
			return openURL(fr.URL)
		}
		if r != nil {
			return openURL(r.URL)
		}
	}
	return nil
}

var _ = event.Hook

// typing says whether keys go into a text field right now (so M is a letter).
func (m *Model) typing() bool {
	switch {
	case m.msgFocus:
		return true
	case m.ov != nil:
		return m.ov.input != nil
	case m.nw != nil:
		return m.nw.focus == fBranch || m.nw.focus == fPath || m.nw.focus == fTask
	case m.scr == scrSettings && m.set != nil:
		return m.set.fields[m.set.focus].kind == sfText
	}
	return false
}

// toggleSelect hands the mouse to the terminal so text can be highlighted and
// copied, and back. Clicks do nothing in Treehouse while it is on.
func (m *Model) toggleSelect() tea.Cmd {
	m.selectOn = !m.selectOn
	if m.selectOn {
		m.setFlash("select mode · drag to highlight, copy with your terminal (⌘C) · M gives the mouse back", false)
		return tea.DisableMouse
	}
	m.setFlash("mouse is back · clicks work again", false)
	return tea.EnableMouseCellMotion
}
