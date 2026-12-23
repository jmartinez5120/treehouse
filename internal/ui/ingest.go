package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jmartinez5120/treehouse/internal/config"
	"github.com/jmartinez5120/treehouse/internal/event"
	"github.com/jmartinez5120/treehouse/internal/gh"
	"github.com/jmartinez5120/treehouse/internal/notify"
	"github.com/jmartinez5120/treehouse/internal/server"
)

// ingest handles one record from the socket.
func (m *Model) ingest(ev event.Event, p *server.Pending) tea.Cmd {
	var w *WT
	if ev.Cwd != "" {
		w = m.wtByPath(ev.Cwd)
	}
	if w == nil && ev.Worktree != "" {
		w = m.wtByBranch(ev.Worktree)
	}
	if w == nil {
		// Not a worktree we know (yet). A sender that waits gets "no
		// opinion" at once.
		if p != nil {
			p.Reply(event.Decision{Decision: "pass"})
		}
		if ev.Kind == event.GH || ev.Kind == event.CI || ev.Kind == event.Git {
			m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Detail, Bad: ev.Failed})
			return nil
		}
		// An agent in a repository nobody onboarded: find the repository,
		// watch it, and replay this event once its worktrees are known.
		if ev.Cwd != "" && !m.dismissed(ev.Cwd) {
			m.holdOrphan(ev)
			return m.discoverRepo(ev.Cwd)
		}
		return nil
	}
	ev.Worktree = w.Branch
	m.elog.write(ev)

	if ev.Kind == event.Git || ev.Kind == event.GH || ev.Kind == event.CI {
		m.pushTicker(tickerItem{TS: ev.TS, Text: w.Branch + " " + ev.Detail, Bad: ev.Failed})
		if ev.Session == "" {
			return nil
		}
	}

	provider := ev.Provider
	if provider == "" {
		provider = "agent"
	}
	id := ev.Session
	if id == "" {
		id = filepath.Base(w.Path)
	}
	key := provider + ":" + id
	s := m.sessions[key]
	if s == nil {
		s = m.newSession(key, id, provider, w.Path, ev.TS)
		s.State = stRunning
	}
	if ev.Model != "" {
		s.Model = ev.Model
	}
	if ev.Transcript != "" && s.Transcript != ev.Transcript {
		s.Transcript = ev.Transcript
		m.watcher.Register(ev.Transcript)
	} else if ev.Transcript != "" {
		m.watcher.Kick()
	}

	// Treehouse only watches. Anything that still asks for an answer (an old
	// hook, a script using emit) gets "no opinion" at once.
	if p != nil {
		p.Reply(event.Decision{Decision: "pass"})
	}
	if ev.Kind == event.Hook && ev.Hook == "PreToolUse" {
		m.onToolStart(s, ev)
		return nil
	}
	m.applyEvent(s, ev, true)
	switch ev.Kind {
	case event.Edit, event.Write, event.Bash:
		w.R.sh.kickGit()
	}
	return nil
}

// onToolStart marks a session working when a tool call starts.
func (m *Model) onToolStart(s *Session, ev event.Event) {
	if s.State != stError {
		s.State = stRunning
	}
	s.Now = nowText(event.Event{Kind: kindOf(ev.Tool), Detail: ev.Detail})
	if ev.Tool == "Bash" {
		s.Now = "running " + ev.Detail
		m.recordMade(s, ev, firstTime(ev.TS, time.Now()), true)
	}
	s.NowSince = time.Now()
	if ev.TS.After(s.LastEvent) {
		s.LastEvent = ev.TS
	}
}

// needsYou reports whether a Claude notification asks the user for something.
func needsYou(msg string) bool {
	l := strings.ToLower(msg)
	return strings.Contains(l, "permission") || strings.Contains(l, "approve") || strings.Contains(l, "needs your")
}

func kindOf(tool string) string {
	switch tool {
	case "Edit", "MultiEdit", "NotebookEdit":
		return event.Edit
	case "Write":
		return event.Write
	case "Bash":
		return event.Bash
	}
	return event.Read
}

// applyEvent folds an agent event into its session. live=false for back-fill.
func (m *Model) applyEvent(s *Session, ev event.Event, live bool) {
	switch ev.Kind {
	case event.Session:
		switch ev.State {
		case event.StateStart:
			// A session that just started has no prompt yet: idle, not working.
			s.State = stIdle
			s.Now = "waiting for a prompt"
		case event.StateIdle:
			s.State = stIdle
			s.Now = "idle"
		case event.StateEnded:
			s.State, s.Ended, s.Reason = stExited, ev.TS, strings.TrimPrefix(ev.Detail, "session ended · ")
			s.Now = "ended"
			s.Jobs = nil // its background jobs die with it
		}
		s.NowSince = ev.TS
		if ev.TS.After(s.LastEvent) {
			s.LastEvent = ev.TS
		}
		if live {
			m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Worktree + " " + ev.Detail})
		}
		return
	case event.Prompt:
		s.State = stRunning
		ev.Kind = event.Think
		ev.Detail = "you: " + ev.Detail
		s.addLog(ev)
		s.Now, s.NowSince = "thinking", ev.TS
		return
	case event.Wait:
		s.addLog(ev)
		// Claude asks for permission or an answer in its own terminal:
		// waiting on you. Its idle reminder means the turn is over: idle.
		s.State = stIdle
		if needsYou(ev.Detail) {
			s.State = stWait
		}
		s.Now, s.NowSince = ev.Detail, ev.TS
		if live && s.State == stWait {
			notify.Send("Treehouse · "+ev.Worktree, ev.Detail)
		}
		return
	case event.Job:
		m.onJob(s, ev)
		return
	case event.Error:
		s.addLog(ev)
		if strings.Contains(ev.Detail, "context limit") {
			s.State, s.Reason = stError, "context limit reached"
			s.Now = "context limit reached"
		}
		if live {
			m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Worktree + " " + ev.Detail, Bad: true})
		}
		return
	}
	s.addLog(ev)
	if ev.Kind == event.Bash {
		// Branches and worktrees the agent creates (back-fill included, so
		// a restart recovers them from the transcript).
		m.recordMade(s, ev, ev.TS, live)
	}
	if live && s.State != stError {
		s.State = stRunning
	}
	if ev.Kind != event.Think || s.Now == "" || live {
		s.Now, s.NowSince = nowText(ev), ev.TS
	}
	if live && ev.Kind == event.Bash && strings.Contains(ev.Detail, " → ") {
		m.pushTicker(tickerItem{TS: ev.TS, Text: ev.Worktree + " ran " + ev.Detail, Bad: ev.Failed})
	}
	if live && ev.Kind == event.Bash && strings.HasPrefix(ev.Detail, "git push") {
		if w := m.wtByPath(s.Worktree); w != nil {
			w.R.sh.kickGH()
		}
	}
}

func (m *Model) notifyOnce(key, title, body string) {
	if m.notified[key] {
		return
	}
	m.notified[key] = true
	notify.Send("Treehouse · "+title, body)
}

// onGH folds a GitHub snapshot in and reacts to changes.
func (m *Model) onGH(rs *repoState, s gh.Snapshot) tea.Cmd {
	for i := range s.PRs {
		s.PRs[i].Root = rs.root()
	}
	for i := range s.Runs {
		s.Runs[i].Root = rs.root()
	}
	first := !rs.ghSynced
	prev := rs.gh
	rs.gh = s
	if s.Err == nil || len(s.PRs) > 0 {
		rs.ghSynced = true
	}
	for _, r := range s.Runs {
		if len(r.Jobs) > 0 {
			m.jobs[r.ID] = r.Jobs
			if r.Status == "completed" {
				rs.sh.mu.Lock()
				rs.sh.haveJobs[r.ID] = true
				rs.sh.mu.Unlock()
			}
		}
	}
	var cmds []tea.Cmd
	tracked := map[string]*WT{}
	for i := range rs.git.WTs {
		tracked[rs.git.WTs[i].Branch] = &rs.git.WTs[i]
	}
	name := rs.label() + " "
	if len(m.repos) < 2 {
		name = ""
	}
	// Workflow runs: notify / hand failures to agents.
	for _, r := range s.Runs {
		old, seen := m.lastRun[r.ID]
		m.lastRun[r.ID] = r.Status + "/" + r.Conclusion
		if first || !seen && time.Since(r.Updated) > 10*time.Minute {
			continue
		}
		if r.Status == "completed" && r.Conclusion == "failure" && old != "completed/failure" {
			w := tracked[r.Branch]
			if w == nil {
				continue
			}
			m.pushTicker(tickerItem{TS: r.Updated, Text: fmt.Sprintf("%s%s %s failed", name, r.Branch, r.File), Bad: true})
			if m.cfg.GitHub.NotifyChecksFail {
				extra := ""
				if m.cfg.GitHub.OnCIFail == "offer" {
					extra = " · press 4 then h to hand the log to the agent"
				}
				m.notifyOnce(fmt.Sprintf("run:%d", r.ID), "checks failed", name+r.Branch+" · "+r.File+extra)
			}
			if m.cfg.GitHub.OnCIFail == "send" {
				run := r
				cmds = append(cmds, m.handRunToAgent(&run, true))
			}
		}
		if r.Status == "completed" && r.Conclusion == "success" && old != "completed/success" && tracked[r.Branch] != nil {
			m.pushTicker(tickerItem{TS: r.Updated, Text: fmt.Sprintf("%s%s %s ✓ passed", name, r.Branch, r.File)})
		}
	}
	// PR changes.
	prevPR := map[int]gh.PR{}
	for _, p := range prev.PRs {
		prevPR[p.Number] = p
	}
	for _, p := range s.PRs {
		old, had := prevPR[p.Number]
		if first {
			if p.State == "MERGED" {
				m.st.MergeSeen[prKey(rs.root(), fmt.Sprintf("#%d", p.Number))] = true
			}
			continue
		}
		if m.cfg.GitHub.NotifyReviewRequested && s.Viewer != "" {
			for _, r := range p.Requested {
				if r == "@"+s.Viewer && (!had || !contains(old.Requested, r)) {
					m.notifyOnce(fmt.Sprintf("review:%s:%d", rs.root(), p.Number), "review requested", fmt.Sprintf("%s#%d %s", name, p.Number, p.Title))
				}
			}
		}
		if had && p.Mergeable == "CONFLICTING" && old.Mergeable != "CONFLICTING" {
			m.pushTicker(tickerItem{TS: time.Now(), Text: fmt.Sprintf("%s#%d conflicts with %s", name, p.Number, p.Base), Bad: true})
			if m.cfg.GitHub.NotifyConflict {
				m.notifyOnce(fmt.Sprintf("prconflict:%s:%d:%s", rs.root(), p.Number, p.HeadSHA), "new conflict", fmt.Sprintf("%s#%d %s conflicts with %s", name, p.Number, p.Branch, p.Base))
			}
		}
		if had && m.cfg.GitHub.NotifyPush && p.HeadSHA != old.HeadSHA {
			notify.Send("Treehouse · push", fmt.Sprintf("%s#%d %s", name, p.Number, p.Branch))
		}
		if mk := prKey(rs.root(), fmt.Sprintf("#%d", p.Number)); p.State == "MERGED" && !m.st.MergeSeen[mk] {
			m.st.MergeSeen[mk] = true
			m.st.save()
			m.pushTicker(tickerItem{TS: p.Merged, Text: fmt.Sprintf("%s%s ← #%d merged", name, p.Base, p.Number)})
			if w := tracked[p.Branch]; w != nil && !w.IsMain {
				cmds = append(cmds, m.afterMerge(p, w.Path))
			}
		}
	}
	// Check-state changes per PR for the ticker.
	for _, p := range s.PRs {
		old, had := prevPR[p.Number]
		if !had || first {
			continue
		}
		pa, fa, ra, ta := p.CheckCounts()
		pb, fb, rb, _ := old.CheckCounts()
		if ra == 0 && rb > 0 && ta > 0 && (pa != pb || fa != fb) {
			glyph := "✓"
			if fa > 0 {
				glyph = "✗"
			}
			m.pushTicker(tickerItem{TS: time.Now(), Text: fmt.Sprintf("%s#%d checks %s %d/%d", name, p.Number, glyph, pa, ta), Bad: fa > 0})
		}
	}
	cmds = append(cmds, m.afterSync(rs))
	return tea.Batch(cmds...)
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// afterSync handles "open draft PR on first push".
func (m *Model) afterSync(r *repoState) tea.Cmd {
	if r.ghc == nil || !r.ghSynced {
		return nil
	}
	var cmds []tea.Cmd
	for _, w := range r.git.WTs {
		l := m.st.Launches[w.Path]
		k := prKey(r.root(), w.Branch)
		if l == nil || !l.DraftOnPush || w.Branch == "" || m.st.DraftsMade[k] || w.Status.Upstream == "" {
			continue
		}
		if r.prFor(w.Branch) != nil {
			m.st.DraftsMade[k] = true
			continue
		}
		m.st.DraftsMade[k] = true
		m.st.save()
		cmds = append(cmds, m.createPR(r, w.Branch, w.Path, true))
	}
	return tea.Batch(cmds...)
}

func (m *Model) createPR(r *repoState, branch, path string, auto bool) tea.Cmd {
	c, base := r.ghc, r.git.Base
	draft := m.cfg.GitHub.NewPR != "ready"
	return func() tea.Msg {
		title := branch
		if cs := gitLogSubject(path); cs != "" {
			title = cs
		}
		body := "Opened by Treehouse."
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		n, err := c.CreatePR(ctx, branch, base, title, body, draft)
		if err != nil {
			return doneMsg{err: fmt.Errorf("open PR for %s: %w", branch, err)}
		}
		kind := "PR"
		if draft {
			kind = "draft PR"
		}
		return doneMsg{text: fmt.Sprintf("opened %s #%d for %s", kind, n, branch), refresh: true}
	}
}

// afterMerge applies the "after PR merges" setting.
func (m *Model) afterMerge(p gh.PR, path string) tea.Cmd {
	switch m.cfg.Worktrees.AfterMerge {
	case "remove":
		if s := m.sessionFor(path); s != nil && s.live() {
			m.setFlash(fmt.Sprintf("#%d merged · %s kept: an agent is still live there", p.Number, p.Branch), false)
			return nil
		}
		for _, c := range m.descendants(path) {
			if m.deleteRisk(c) != "" { // its work is not in the PR that merged: ask
				m.ov = m.confirmRemove(fmt.Sprintf("#%d merged", p.Number),
					fmt.Sprintf("Remove worktree %s and delete branch %s?", config.Tilde(path), p.Branch), path, p.Branch)
				return nil
			}
		}
		return m.removeWorktreeAnd(path, p.Branch, true, false) // nobody was asked: locks hold
	case "ask":
		m.ov = m.confirmRemove(fmt.Sprintf("#%d merged", p.Number),
			fmt.Sprintf("Remove worktree %s and delete branch %s?", config.Tilde(path), p.Branch), path, p.Branch)
	}
	return nil
}
