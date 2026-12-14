package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"deckhand/internal/config"
	"deckhand/internal/event"
	"deckhand/internal/git"
	"deckhand/internal/term"
	"deckhand/internal/theme"
)

const helpText = `deckhand · keys

  1 2 3 4 ,      Bridge · Agents · PRs · CI · Settings
  n              new worktree
  ⏎              attach to the selected worktree's session (starts one if none)
  a A d e v      approve · always allow · deny · edit command · view diff
  i              message the agent
  r / m          rebase onto base · merge base in (aborted cleanly on conflict)
  p              open the PR (pushes and opens one if there is none)
  h              hand the conflict / CI failure log to the agent
  R              re-run failed CI jobs (CI) · restart session (Agents) · request review (PRs)
  x              kill agent · on an errored session: discard worktree
  / s            filter · sort (activity, name, state)
  t              cycle theme
  ? q            help · quit

Agents   ←↑↓→ move · s stop the current turn · l full log · z zoom
         r resume with summary · c compact & restart (errored sessions)
PRs      c checkout (worktree for the PR branch) · d diff · o $EDITOR · f all PRs
CI       w watch (5s refresh) · l full job log · o open on GitHub

Agents report through Claude Code hooks deckhand writes into each worktree's
.claude/settings.local.json. To see sessions started anywhere, run once:
    deckhand install-hooks --global
`

func (m *Model) onKey(k tea.KeyMsg) tea.Cmd {
	if k.String() == "ctrl+c" {
		return m.quit(true)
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
	case "t":
		m.setTheme(theme.Next(m.th.Name))
		_ = config.Save(m.cfg)
		return nil
	case "?":
		m.ov = textOverlay("HELP", helpText, false)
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

func (m *Model) quit(force bool) tea.Cmd {
	if n := len(m.approvals); n > 0 && !force {
		m.ov = confirmOverlay("QUIT", fmt.Sprintf("%s still waiting. Quitting releases them: the agents fall back to their own permission prompt. Quit?", plural(n, "held call is")), func(m *Model) tea.Cmd {
			return tea.Quit
		})
		return nil
	}
	return tea.Quit
}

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
			if w := m.wtByBranch(p.Branch); w != nil {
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

// approvalKeys handles a A d e v for the current approval.
func (m *Model) approvalKeys(key string) (tea.Cmd, bool) {
	switch key {
	case "a", "A", "d", "e", "v":
	default:
		return nil, false
	}
	a := m.currentApproval()
	if a == nil {
		if key == "a" || key == "d" {
			if n := len(m.approvals); n > 0 {
				m.setFlash(fmt.Sprintf("nothing held here · %s elsewhere (◈ in the worktree list)", plural(n, "call waits")), false)
			} else {
				m.setFlash("nothing is waiting for approval", false)
			}
			return nil, true
		}
		return nil, false
	}
	switch key {
	case "a":
		m.decide(a, "allow", "approved in deckhand", nil)
	case "A":
		m.alwaysAllow(a)
	case "d":
		m.decide(a, "deny", "Denied by the user in deckhand. Do not retry this; explain what you needed it for or find another way.", nil)
	case "e":
		if a.Ev.Tool != "Bash" {
			m.setFlash("only Bash commands can be edited", true)
			return nil, true
		}
		cmd, _ := a.Ev.Input["command"].(string)
		id := a.ID
		m.ov = m.promptOverlay("EDIT COMMAND · approve the edited version", cmd, "the agent runs your version instead of its own", func(m *Model, v string) tea.Cmd {
			a := m.approvals[id]
			if a == nil || strings.TrimSpace(v) == "" {
				return nil
			}
			in := map[string]any{}
			for k, x := range a.Ev.Input {
				in[k] = x
			}
			in["command"] = v
			m.decide(a, "allow", "approved with an edited command in deckhand", in)
			return nil
		})
	case "v":
		m.ov = textOverlay("DIFF ─ "+a.Ev.Tool+" "+a.Ev.Detail, m.approvalDiff(a), true)
	}
	return nil, true
}

func (m *Model) approvalDiff(a *Approval) string {
	in := a.Ev.Input
	str := func(k string) string { v, _ := in[k].(string); return v }
	switch a.Ev.Tool {
	case "Edit":
		return unified(a.Ev.Detail, str("old_string"), str("new_string"))
	case "MultiEdit":
		var b strings.Builder
		if edits, ok := in["edits"].([]any); ok {
			for _, e := range edits {
				if mm, ok := e.(map[string]any); ok {
					o, _ := mm["old_string"].(string)
					n, _ := mm["new_string"].(string)
					b.WriteString(unified(a.Ev.Detail, o, n) + "\n")
				}
			}
		}
		return b.String()
	case "Write":
		var b strings.Builder
		fmt.Fprintf(&b, "+++ %s (new contents)\n", a.Ev.Detail)
		for _, l := range strings.Split(str("content"), "\n") {
			b.WriteString("+" + l + "\n")
		}
		return b.String()
	}
	w := m.wtByPath(a.WT)
	if w == nil {
		return "(no worktree)"
	}
	d := git.DiffText(w.Path)
	if strings.TrimSpace(d) == "" {
		d = "(working tree is clean)"
	}
	return fmt.Sprintf("$ %s\n\nworking tree of %s:\n\n%s", str("command"), w.Branch, d)
}

func unified(file, old, new string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n@@\n", file, file)
	for _, l := range strings.Split(old, "\n") {
		b.WriteString("-" + l + "\n")
	}
	for _, l := range strings.Split(new, "\n") {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

func (m *Model) bridgeKey(k tea.KeyMsg) tea.Cmd {
	if c, ok := m.approvalKeys(k.String()); ok {
		return c
	}
	ls := m.lanes()
	w := m.selectedWT()
	switch k.String() {
	case "up", "k":
		m.sel = clamp(m.sel-1, 0, max(0, len(ls)-1))
	case "down", "j":
		m.sel = clamp(m.sel+1, 0, max(0, len(ls)-1))
	case "home", "g":
		m.sel = 0
	case "end", "G":
		m.sel = max(0, len(ls)-1)
	case "enter":
		if w != nil {
			return m.attach(w.Path, w.Branch)
		}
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
		if p := m.prFor(w.Branch); p != nil {
			return openURL(p.URL)
		}
		wt := *w
		m.ov = confirmOverlay("OPEN PR", fmt.Sprintf("Push %s to %s and open a %s PR against %s?", w.Branch, m.repo.Remote, map[bool]string{true: "draft", false: "ready"}[m.cfg.GitHub.NewPR != "ready"], m.git.Base), func(m *Model) tea.Cmd {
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
		m.ov = m.promptOverlay("FILTER WORKTREES", m.filter, "matches branch names and paths · empty clears", func(m *Model, v string) tea.Cmd {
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
	}
	return nil
}

func (m *Model) agentsKey(k tea.KeyMsg) tea.Cmd {
	if c, ok := m.approvalKeys(k.String()); ok {
		return c
	}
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
	case "enter":
		if w != nil {
			return m.attach(w.Path, w.Branch)
		}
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
	if p != nil {
		w = m.wtByBranch(p.Branch)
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
		if p == nil || m.ghc == nil {
			return nil
		}
		num := p.Number
		m.ov = m.promptOverlay(fmt.Sprintf("REQUEST REVIEW · #%d", num), "", "a GitHub user (@name) or team (org/team)", func(m *Model, v string) tea.Cmd {
			if strings.TrimSpace(v) == "" {
				return nil
			}
			c := m.ghc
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
		if p == nil {
			return nil
		}
		dir := m.repo.Root
		head := m.repo.Remote + "/" + p.Branch
		if w != nil {
			dir, head = w.Path, "HEAD"
		}
		d, err := git.Run(dir, "diff", m.git.BaseRef+"..."+head)
		if err != nil {
			m.setFlash(err.Error(), true)
			return nil
		}
		m.ov = textOverlay(fmt.Sprintf("DIFF ─ #%d %s ⇄ %s", p.Number, p.Branch, m.git.Base), firstNonEmpty(d, "(no changes)"), true)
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
		m.sh.mu.Lock()
		m.sh.watch = !m.sh.watch
		on := m.sh.watch
		m.sh.mu.Unlock()
		if on {
			m.sh.kickGH()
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
